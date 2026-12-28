// Comando dato: servidor web de DaTo y herramientas de administración.
//
//	dato                 arranca el servidor
//	dato migrar          aplica los cambios pendientes de la base de datos
//	dato migrar --ver    muestra qué cambiaría, sin tocar nada
//	dato crear-admin     crea o reactiva un administrador (pide la contraseña)
//	dato datos-demo      carga datos de ejemplo en una base LOCAL vacía (solo desarrollo)
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/judafago98/dato/internal/config"
	"github.com/judafago98/dato/internal/db"
	"github.com/judafago98/dato/internal/handlers"
	"github.com/judafago98/dato/internal/logging"
	"github.com/judafago98/dato/internal/security"
	"github.com/judafago98/dato/internal/services"
)

func main() {
	if err := correr(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func correr(args []string) error {
	if err := config.CargarDotEnv(".env"); err != nil {
		return fmt.Errorf("no se pudo leer .env: %w", err)
	}
	cfg, err := config.Cargar()
	if err != nil {
		return err
	}
	orden := "servir"
	if len(args) > 0 {
		orden = args[0]
	}
	if orden == "ayuda" || orden == "-h" || orden == "--help" {
		fmt.Println("Uso: dato [servir | migrar [--ver] | crear-admin | datos-demo]")
		return nil
	}
	base, err := db.Abrir(cfg)
	if err != nil {
		return fmt.Errorf("no se pudo conectar a la base de datos: %w", err)
	}
	defer base.Cerrar()
	ctx := context.Background()

	switch orden {
	case "servir":
		return servir(ctx, cfg, base)
	case "migrar":
		soloVer := len(args) > 1 && (args[1] == "--ver" || args[1] == "--dry-run")
		informe, err := base.Migrar(ctx, soloVer)
		for _, l := range informe {
			fmt.Println(l)
		}
		if err == nil && !soloVer {
			fmt.Println("Base de datos al día.")
		}
		return err
	case "crear-admin":
		return crearAdmin(ctx, base)
	case "datos-demo":
		return datosDemo(ctx, cfg, base)
	}
	return fmt.Errorf("orden desconocida: %s (usa: dato ayuda)", orden)
}

func servir(ctx context.Context, cfg *config.Config, base *db.DB) error {
	cerrarLog, err := logging.Configurar(cfg.LogDir, cfg.LogLevel, cfg.LogMaxMB, cfg.LogBackups)
	if err != nil {
		return err
	}
	defer cerrarLog()

	pendientes, err := base.MigracionesPendientes(ctx)
	if err != nil {
		return fmt.Errorf("no se pudo revisar la base de datos: %w", err)
	}
	if pendientes > 0 {
		return fmt.Errorf("la base de datos tiene %d cambios pendientes. Ejecuta primero: dato migrar --ver y luego dato migrar", pendientes)
	}

	app, err := handlers.Nueva(cfg, services.Nuevo(base, cfg))
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		Handler:           app.Rutas(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 16,
	}
	fin := make(chan error, 1)
	go func() {
		slog.Info("DaTo escuchando", "direccion", srv.Addr, "entorno", cfg.Env)
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			fin <- err
		}
	}()
	senal := make(chan os.Signal, 1)
	signal.Notify(senal, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-fin:
		return err
	case <-senal:
		slog.Info("apagando")
		c, cancelar := context.WithTimeout(ctx, 15*time.Second)
		defer cancelar()
		return srv.Shutdown(c)
	}
}

func preguntar(lector *bufio.Reader, texto string) string {
	fmt.Print(texto)
	linea, _ := lector.ReadString('\n')
	return strings.TrimSpace(linea)
}

// crearAdmin crea un administrador, o le pone contraseña nueva y lo reactiva
// si ya existe. La contraseña se lee del teclado: no queda en el historial de
// la terminal ni en ningún archivo.
func crearAdmin(ctx context.Context, base *db.DB) error {
	if n, err := base.MigracionesPendientes(ctx); err != nil {
		return err
	} else if n > 0 {
		return errors.New("ejecuta primero: dato migrar")
	}
	lector := bufio.NewReader(os.Stdin)
	usuario := preguntar(lector, "Usuario: ")
	nombre := preguntar(lector, "Nombre completo: ")
	clave := preguntar(lector, "Contraseña (mínimo 8 caracteres): ")
	if usuario == "" || nombre == "" {
		return errors.New("el usuario y el nombre son obligatorios")
	}
	hash, err := security.HashClave(clave)
	if err != nil {
		return err
	}
	if _, err := base.SQL.ExecContext(ctx, `INSERT IGNORE INTO Roles (nombre_rol) VALUES ('Administrador')`); err != nil {
		return err
	}
	res, err := base.SQL.ExecContext(ctx, `UPDATE Usuarios SET password_hash = ?, nombre_completo = ?, rol = 'Administrador', activo = 1 WHERE username = ?`, hash, nombre, usuario)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := base.SQL.ExecContext(ctx, `INSERT INTO Usuarios (username, password_hash, nombre_completo, rol, activo) VALUES (?, ?, ?, 'Administrador', 1)`, usuario, hash, nombre); err != nil {
			return err
		}
	}
	fmt.Println("Administrador listo:", usuario)
	return nil
}

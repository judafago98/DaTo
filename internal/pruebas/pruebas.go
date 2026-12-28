// Package pruebas prepara una base de datos desechable para las pruebas de
// integración. Solo se usa desde archivos _test.go.
//
// Las pruebas se saltan si no está definida DATO_TEST_DB_NAME, y se niegan a
// correr contra un servidor que no sea local: cada prueba BORRA todas las
// tablas de esa base.
package pruebas

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/judafago98/dato/internal/config"
	"github.com/judafago98/dato/internal/db"
	"github.com/judafago98/dato/internal/services"
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// Raiz devuelve la carpeta raíz del repositorio.
func Raiz() string {
	_, archivo, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(archivo), "..", "..")
}

// Config arma la configuración de pruebas.
func Config(t testing.TB) *config.Config {
	t.Helper()
	nombre := os.Getenv("DATO_TEST_DB_NAME")
	if nombre == "" {
		t.Skip("sin base de pruebas: define DATO_TEST_DB_NAME (ver README)")
	}
	host := env("DATO_TEST_DB_HOST", "127.0.0.1")
	if host != "127.0.0.1" && host != "localhost" {
		t.Fatal("las pruebas solo corren contra una base local, porque borran todas las tablas")
	}
	if !strings.Contains(nombre, "test") && !strings.Contains(nombre, "prueba") {
		t.Fatal("el nombre de la base de pruebas debe contener 'test' o 'prueba'")
	}
	puerto, _ := strconv.Atoi(env("DATO_TEST_DB_PORT", "3306"))
	tz, err := time.LoadLocation("America/Bogota")
	if err != nil {
		t.Fatal(err)
	}
	return &config.Config{
		Env: "dev", Host: "127.0.0.1", Port: 0,
		SessionKey: []byte("clave-de-sesion-solo-para-pruebas-000000"), CSRFKey: []byte("clave-csrf-solo-para-pruebas-11111111111"),
		SessionTTL: 30 * time.Minute, PortalTTL: 15 * time.Minute, PublicBaseURL: "https://dato.example", TZ: tz,
		DBHost: host, DBPort: puerto, DBUser: env("DATO_TEST_DB_USER", "root"), DBPassword: os.Getenv("DATO_TEST_DB_PASSWORD"), DBName: nombre,
		DBMaxOpen: 10, DBMaxIdle: 5, DBConnectTimeout: 5 * time.Second,
		CapitalInicial: 100000000, TasasPermitidas: []float64{0, 1, 2, 3, 4, 5},
		RateLimitLogin: config.Limite{Intentos: 5, Ventana: 15 * time.Minute}, RateLimitPortal: config.Limite{Intentos: 10, Ventana: 15 * time.Minute},
	}
}

// Base devuelve un servicio sobre una base recién creada: esquema inferido,
// migraciones y los datos mínimos (un administrador, un vendedor, la caja
// general con 50 millones, dos cuentas y los módulos).
func Base(t testing.TB) (*services.Servicio, *config.Config) {
	t.Helper()
	cfg := Config(t)
	base, err := db.Abrir(cfg)
	if err != nil {
		t.Fatalf("no se pudo abrir la base de pruebas: %v", err)
	}
	t.Cleanup(func() { base.Cerrar() })
	ctx := context.Background()
	ej := func(q string, args ...any) {
		t.Helper()
		if _, err := base.SQL.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	tablas, err := db.Todas(ctx, base.SQL, `SELECT table_name AS t FROM information_schema.tables WHERE table_schema = DATABASE()`)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range tablas {
		ej("DROP TABLE `" + f.S("t") + "`")
	}
	esquema, err := os.ReadFile(filepath.Join(Raiz(), "sql", "schema_inferido.sql"))
	if err != nil {
		t.Fatal(err)
	}
	var lineas []string
	for _, l := range strings.Split(string(esquema), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), "--") {
			lineas = append(lineas, l)
		}
	}
	for _, s := range strings.Split(strings.Join(lineas, "\n"), ";") {
		if s = strings.TrimSpace(s); s != "" {
			ej(s)
		}
	}
	// La contraseña del administrador se deja en texto plano a propósito, como en la base real, para probar la migración a bcrypt.
	ej(`INSERT INTO Usuarios (username, password_hash, nombre_completo, rol) VALUES ('admin', 'clave-vieja', 'Admin Pruebas', 'Administrador'), ('vendedor', 'otra-clave-vieja', 'Vendedor Pruebas', 'Vendedor')`)
	if _, err := base.Migrar(ctx, false); err != nil {
		t.Fatalf("migración: %v", err)
	}
	ej(`INSERT INTO Roles (nombre_rol) VALUES ('Administrador'), ('Vendedor')`)
	for _, m := range services.Modulos {
		ej(`INSERT INTO Modulos_Sistema (nombre_interno, nombre_visible) VALUES (?, ?)`, m.Interno, m.Visible)
	}
	ej(`INSERT INTO Permisos_Rol (id_role, id_modulo) SELECT r.id_role, m.id_modulo FROM Roles r, Modulos_Sistema m WHERE r.nombre_rol = 'Vendedor' AND m.nombre_interno IN ('ventas', 'pagos', 'clientes')`)
	ej(`INSERT INTO Bolsas_Capital (nombre_bolsa, saldo_actual, inversion_inicial, fecha_creacion) VALUES ('Caja General', 50000000, 50000000, '2026-01-01')`)
	ej(`INSERT INTO Cuentas_Bancarias (nombre_cuenta) VALUES ('Banco'), ('Efectivo')`)
	return services.Nuevo(base, cfg), cfg
}

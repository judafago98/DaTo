// Package logging configura los registros de la aplicación: JSON en la
// salida estándar (para systemd/journald) y en un archivo que rota por tamaño.
package logging

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
)

// Configurar instala el logger global y devuelve una función de cierre.
func Configurar(dir, nivel string, maxMB, respaldos int) (func(), error) {
	var lvl slog.Level
	switch nivel {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	salidas := []io.Writer{os.Stdout}
	cerrar := func() {}
	if dir != "" {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("no se pudo crear la carpeta de logs: %w", err)
		}
		rot, err := nuevoRotativo(filepath.Join(dir, "dato.log"), int64(maxMB)*1024*1024, respaldos)
		if err != nil {
			return nil, err
		}
		salidas = append(salidas, rot)
		cerrar = func() { rot.Close() }
	}
	h := slog.NewJSONHandler(io.MultiWriter(salidas...), &slog.HandlerOptions{Level: lvl})
	slog.SetDefault(slog.New(h))
	return cerrar, nil
}

// rotativo escribe en un archivo y lo rota cuando supera el tamaño máximo:
// dato.log pasa a dato.log.1, este a dato.log.2, y así hasta "respaldos".
type rotativo struct {
	mu        sync.Mutex
	ruta      string
	max       int64
	respaldos int
	f         *os.File
	tam       int64
}

func nuevoRotativo(ruta string, max int64, respaldos int) (*rotativo, error) {
	if max <= 0 {
		max = 5 * 1024 * 1024
	}
	r := &rotativo{ruta: ruta, max: max, respaldos: respaldos}
	if err := r.abrir(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *rotativo) abrir() error {
	f, err := os.OpenFile(r.ruta, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	r.f, r.tam = f, info.Size()
	return nil
}

func (r *rotativo) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tam+int64(len(p)) > r.max {
		r.rotar()
	}
	n, err := r.f.Write(p)
	r.tam += int64(n)
	return n, err
}

func (r *rotativo) rotar() {
	r.f.Close()
	if r.respaldos <= 0 {
		os.Remove(r.ruta)
	} else {
		os.Remove(fmt.Sprintf("%s.%d", r.ruta, r.respaldos))
		for i := r.respaldos - 1; i >= 1; i-- {
			os.Rename(fmt.Sprintf("%s.%d", r.ruta, i), fmt.Sprintf("%s.%d", r.ruta, i+1))
		}
		os.Rename(r.ruta, r.ruta+".1")
	}
	if err := r.abrir(); err != nil {
		// Si no se puede reabrir, se sigue escribiendo solo en la salida estándar.
		r.f, _ = os.OpenFile(os.DevNull, os.O_WRONLY, 0)
		r.tam = 0
	}
}

func (r *rotativo) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.f.Close()
}

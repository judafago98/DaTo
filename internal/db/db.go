// Package db envuelve database/sql para TiDB Cloud (protocolo MySQL) con TLS
// verificado, zona horaria de Bogotá y transacciones reales.
//
// La aplicación anterior trabajaba con autocommit, de modo que una venta que
// fallaba a la mitad dejaba datos a medias. Aquí toda operación que escribe
// en más de una tabla pasa por Tx, que confirma solo si todo salió bien.
package db

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/judafago98/dato/internal/config"
)

// DB es el punto de acceso a la base de datos.
type DB struct {
	SQL *sql.DB
	TZ  *time.Location
}

// Q es lo que comparten una conexión del pool y una transacción, para que los
// servicios puedan leer con cualquiera de las dos.
type Q interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Abrir crea el pool de conexiones y comprueba que la base responde.
func Abrir(c *config.Config) (*DB, error) {
	cfg := mysql.NewConfig()
	cfg.User = c.DBUser
	cfg.Passwd = c.DBPassword
	cfg.Net = "tcp"
	cfg.Addr = fmt.Sprintf("%s:%d", c.DBHost, c.DBPort)
	cfg.DBName = c.DBName
	cfg.ParseTime = true
	cfg.Loc = c.TZ
	cfg.Timeout = c.DBConnectTimeout
	cfg.ReadTimeout = 30 * time.Second
	cfg.WriteTimeout = 30 * time.Second
	cfg.Collation = "utf8mb4_general_ci"
	// La sesión SQL trabaja en hora de Bogotá, igual que la aplicación:
	// NOW() y CURDATE() dejan de depender de la hora del servidor.
	_, offset := time.Now().In(c.TZ).Zone()
	signo := "+"
	if offset < 0 {
		signo = "-"
		offset = -offset
	}
	cfg.Params = map[string]string{
		"time_zone": fmt.Sprintf("'%s%02d:%02d'", signo, offset/3600, (offset%3600)/60),
	}

	if c.DBTLS {
		tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: c.DBHost}
		if c.DBTLSCA != "" {
			pem, err := os.ReadFile(c.DBTLSCA)
			if err != nil {
				return nil, fmt.Errorf("no se pudo leer DB_TLS_CA: %w", err)
			}
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(pem) {
				return nil, errors.New("DB_TLS_CA no contiene certificados válidos")
			}
			tlsCfg.RootCAs = pool
		}
		if !c.DBTLSVerify {
			tlsCfg.InsecureSkipVerify = true // solo permitido fuera de producción (config lo valida)
		}
		if err := mysql.RegisterTLSConfig("dato", tlsCfg); err != nil {
			return nil, err
		}
		cfg.TLSConfig = "dato"
	}

	conector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, err
	}
	sqlDB := sql.OpenDB(conector)
	sqlDB.SetMaxOpenConns(c.DBMaxOpen)
	sqlDB.SetMaxIdleConns(c.DBMaxIdle)
	sqlDB.SetConnMaxLifetime(5 * time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), c.DBConnectTimeout+5*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("no se pudo conectar a la base de datos: %w", err)
	}
	return &DB{SQL: sqlDB, TZ: c.TZ}, nil
}

// Cerrar libera el pool.
func (d *DB) Cerrar() error { return d.SQL.Close() }

// Tx ejecuta fn dentro de una transacción. Confirma si fn termina bien y
// revierte ante cualquier error o pánico: o queda todo escrito o no queda nada.
func (d *DB) Tx(ctx context.Context, fn func(tx *sql.Tx) error) (err error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
		if err != nil {
			_ = tx.Rollback()
			return
		}
		err = tx.Commit()
	}()
	return fn(tx)
}

// Fila es un registro leído de la base, con acceso por nombre de columna.
type Fila map[string]any

// F devuelve el campo como número decimal (0 si es NULL o no existe).
func (f Fila) F(k string) float64 {
	switch v := f[k].(type) {
	case float64:
		return v
	case int64:
		return float64(v)
	case string:
		n, _ := strconv.ParseFloat(v, 64)
		return n
	case bool:
		if v {
			return 1
		}
	}
	return 0
}

// I devuelve el campo como entero (0 si es NULL o no existe).
func (f Fila) I(k string) int64 {
	switch v := f[k].(type) {
	case int64:
		return v
	case float64:
		return int64(v)
	case string:
		n, _ := strconv.ParseInt(v, 10, 64)
		return n
	case bool:
		if v {
			return 1
		}
	}
	return 0
}

// S devuelve el campo como texto ("" si es NULL o no existe).
func (f Fila) S(k string) string {
	switch v := f[k].(type) {
	case string:
		return v
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case time.Time:
		return v.Format("2006-01-02")
	}
	return ""
}

// T devuelve el campo como fecha (cero si es NULL o no existe).
func (f Fila) T(k string) time.Time {
	if v, ok := f[k].(time.Time); ok {
		return v
	}
	return time.Time{}
}

// B devuelve el campo como verdadero/falso.
func (f Fila) B(k string) bool { return f.I(k) != 0 }

// Nulo indica si el campo es NULL o no existe.
func (f Fila) Nulo(k string) bool { return f[k] == nil }

// Todas ejecuta una consulta y devuelve todas las filas.
func Todas(ctx context.Context, q Q, query string, args ...any) ([]Fila, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	tipos, err := rows.ColumnTypes()
	if err != nil {
		return nil, err
	}
	var out []Fila
	for rows.Next() {
		crudos := make([]any, len(cols))
		dest := make([]any, len(cols))
		for i := range crudos {
			dest[i] = &crudos[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		fila := make(Fila, len(cols))
		for i, c := range cols {
			fila[c] = normalizar(crudos[i], tipos[i].DatabaseTypeName())
		}
		out = append(out, fila)
	}
	return out, rows.Err()
}

// Una ejecuta una consulta y devuelve la primera fila, o nil si no hay.
func Una(ctx context.Context, q Q, query string, args ...any) (Fila, error) {
	filas, err := Todas(ctx, q, query, args...)
	if err != nil || len(filas) == 0 {
		return nil, err
	}
	return filas[0], nil
}

// Exec ejecuta una sentencia de escritura.
func Exec(ctx context.Context, q Q, query string, args ...any) (sql.Result, error) {
	return q.ExecContext(ctx, query, args...)
}

// normalizar convierte lo que entrega el driver a tipos de Go sencillos:
// enteros a int64, decimales a float64, fechas a time.Time y lo demás a string.
func normalizar(v any, tipo string) any {
	if v == nil {
		return nil
	}
	tipo = strings.ToUpper(tipo)
	switch x := v.(type) {
	case []byte:
		s := string(x)
		switch {
		case strings.Contains(tipo, "DECIMAL"), tipo == "FLOAT", tipo == "DOUBLE", tipo == "NEWDECIMAL":
			n, err := strconv.ParseFloat(s, 64)
			if err == nil {
				return n
			}
		case strings.Contains(tipo, "INT"), tipo == "YEAR":
			n, err := strconv.ParseInt(s, 10, 64)
			if err == nil {
				return n
			}
		}
		return s
	case int64, float64, time.Time, string, bool:
		return x
	case float32:
		return float64(x)
	case int32:
		return int64(x)
	case uint64:
		return int64(x)
	}
	return fmt.Sprint(v)
}

// EsDuplicado indica si el error es una violación de llave única (1062).
func EsDuplicado(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == 1062
}

// Lugares devuelve "?, ?, ?" para n parámetros de una cláusula IN.
func Lugares(n int) string {
	if n <= 0 {
		return "NULL"
	}
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

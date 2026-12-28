// Package config lee la configuración desde variables de entorno (y, si
// existe, desde un archivo .env) y la valida al arrancar. La aplicación no
// arranca si falta una variable obligatoria: es preferible fallar al inicio
// que descubrirlo a mitad de una venta.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config reúne todos los valores que la aplicación necesita para funcionar.
type Config struct {
	Env           string // "dev" o "prod"
	Host          string
	Port          int
	SessionKey    []byte
	CSRFKey       []byte
	CookieSecure  bool
	SessionTTL    time.Duration
	PortalTTL     time.Duration
	PublicBaseURL string
	TZ            *time.Location

	DBHost           string
	DBPort           int
	DBUser           string
	DBPassword       string
	DBName           string
	DBTLS            bool // cifrar la conexión
	DBTLSVerify      bool // validar certificado y nombre del servidor
	DBTLSCA          string
	DBMaxOpen        int
	DBMaxIdle        int
	DBConnectTimeout time.Duration

	CapitalInicial  float64
	TasasPermitidas []float64
	RateLimitLogin  Limite
	RateLimitPortal Limite
	TrustedProxy    string
	LogDir          string
	LogLevel        string
	LogMaxMB        int
	LogBackups      int
}

// Limite expresa "N intentos por ventana", por ejemplo 5/15m.
type Limite struct {
	Intentos int
	Ventana  time.Duration
}

// EsDev indica si la aplicación corre en modo desarrollo.
func (c *Config) EsDev() bool { return c.Env == "dev" }

// CargarDotEnv lee un archivo .env sencillo (CLAVE=valor, comentarios con #)
// y exporta las claves que aún no estén definidas en el entorno. Las
// variables reales del sistema siempre ganan sobre el archivo.
func CargarDotEnv(ruta string) error {
	f, err := os.Open(ruta)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		linea := strings.TrimSpace(sc.Text())
		if linea == "" || strings.HasPrefix(linea, "#") {
			continue
		}
		linea = strings.TrimPrefix(linea, "export ")
		clave, valor, ok := strings.Cut(linea, "=")
		if !ok {
			continue
		}
		clave = strings.TrimSpace(clave)
		valor = strings.TrimSpace(valor)
		if len(valor) >= 2 && (valor[0] == '"' && valor[len(valor)-1] == '"' || valor[0] == '\'' && valor[len(valor)-1] == '\'') {
			valor = valor[1 : len(valor)-1]
		}
		if _, existe := os.LookupEnv(clave); !existe {
			os.Setenv(clave, valor)
		}
	}
	return sc.Err()
}

// Cargar construye la configuración a partir del entorno.
func Cargar() (*Config, error) {
	var errs []string
	obligatoria := func(k string) string {
		v := strings.TrimSpace(os.Getenv(k))
		if v == "" {
			errs = append(errs, "falta la variable obligatoria "+k)
		}
		return v
	}
	texto := func(k, def string) string {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
		return def
	}
	entero := func(k string, def int) int {
		v := strings.TrimSpace(os.Getenv(k))
		if v == "" {
			return def
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s debe ser un número entero", k))
			return def
		}
		return n
	}
	booleano := func(k string, def bool) bool {
		v := strings.ToLower(strings.TrimSpace(os.Getenv(k)))
		switch v {
		case "":
			return def
		case "1", "true", "si", "sí", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		}
		errs = append(errs, fmt.Sprintf("%s debe ser 1 o 0", k))
		return def
	}
	duracion := func(k string, def time.Duration) time.Duration {
		v := strings.TrimSpace(os.Getenv(k))
		if v == "" {
			return def
		}
		d, err := time.ParseDuration(v)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s debe ser una duración como 10s o 5m", k))
			return def
		}
		return d
	}
	limite := func(k, def string) Limite {
		v := texto(k, def)
		n, d, ok := strings.Cut(v, "/")
		intentos, err1 := strconv.Atoi(strings.TrimSpace(n))
		ventana, err2 := time.ParseDuration(strings.TrimSpace(d))
		if !ok || err1 != nil || err2 != nil || intentos <= 0 || ventana <= 0 {
			errs = append(errs, fmt.Sprintf("%s debe tener la forma 5/15m", k))
			return Limite{Intentos: 5, Ventana: 15 * time.Minute}
		}
		return Limite{Intentos: intentos, Ventana: ventana}
	}

	c := &Config{
		Env:              strings.ToLower(texto("APP_ENV", "prod")),
		Host:             texto("HOST", "127.0.0.1"),
		Port:             entero("PORT", 8000),
		CookieSecure:     booleano("COOKIE_SECURE", true),
		SessionTTL:       time.Duration(entero("SESSION_LIFETIME_MINUTES", 480)) * time.Minute,
		PortalTTL:        time.Duration(entero("PORTAL_SESSION_MINUTES", 15)) * time.Minute,
		PublicBaseURL:    strings.TrimRight(texto("PUBLIC_BASE_URL", ""), "/"),
		DBHost:           obligatoria("DB_HOST"),
		DBPort:           entero("DB_PORT", 4000),
		DBUser:           obligatoria("DB_USER"),
		DBPassword:       obligatoria("DB_PASSWORD"),
		DBName:           obligatoria("DB_NAME"),
		DBTLS:            booleano("DB_TLS", true),
		DBTLSVerify:      booleano("DB_TLS_VERIFY", true),
		DBTLSCA:          texto("DB_TLS_CA", ""),
		DBMaxOpen:        entero("DB_MAX_OPEN", 5),
		DBMaxIdle:        entero("DB_MAX_IDLE", 2),
		DBConnectTimeout: duracion("DB_CONNECT_TIMEOUT", 10*time.Second),
		RateLimitLogin:   limite("RATELIMIT_LOGIN", "5/15m"),
		RateLimitPortal:  limite("RATELIMIT_PORTAL", "10/15m"),
		TrustedProxy:     texto("TRUSTED_PROXY", "127.0.0.1"),
		LogDir:           texto("LOG_DIR", "logs"),
		LogLevel:         strings.ToLower(texto("LOG_LEVEL", "info")),
		LogMaxMB:         entero("LOG_MAX_MB", 5),
		LogBackups:       entero("LOG_BACKUPS", 5),
	}

	if c.Env != "dev" && c.Env != "prod" {
		errs = append(errs, "APP_ENV debe ser dev o prod")
	}

	sk := obligatoria("SESSION_KEY")
	ck := obligatoria("CSRF_KEY")
	if sk != "" && len(sk) < 32 {
		errs = append(errs, "SESSION_KEY debe tener al menos 32 caracteres")
	}
	if ck != "" && len(ck) < 32 {
		errs = append(errs, "CSRF_KEY debe tener al menos 32 caracteres")
	}
	if sk != "" && sk == ck {
		errs = append(errs, "SESSION_KEY y CSRF_KEY deben ser distintas")
	}
	c.SessionKey, c.CSRFKey = []byte(sk), []byte(ck)

	zona := texto("TZ", "America/Bogota")
	loc, err := time.LoadLocation(zona)
	if err != nil {
		errs = append(errs, "TZ no es una zona horaria válida: "+zona)
		loc = time.FixedZone("-05", -5*3600)
	}
	c.TZ = loc

	capIni := obligatoria("CAPITAL_INICIAL")
	if capIni != "" {
		v, err := strconv.ParseFloat(strings.ReplaceAll(capIni, ".", ""), 64)
		if err != nil || v <= 0 {
			errs = append(errs, "CAPITAL_INICIAL debe ser un número de pesos mayor que cero, sin puntos ni comas")
		}
		c.CapitalInicial = v
	}

	for _, t := range strings.Split(texto("TASAS_PERMITIDAS", "0,1,2,3,4,5"), ",") {
		v, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		if err != nil || v < 0 || v > 100 {
			errs = append(errs, "TASAS_PERMITIDAS debe ser una lista como 0,1,2,3,4,5")
			continue
		}
		c.TasasPermitidas = append(c.TasasPermitidas, v)
	}

	if c.Env == "prod" && !c.DBTLS {
		errs = append(errs, "en producción la conexión a la base debe ir cifrada (DB_TLS=1)")
	}
	if c.Env == "prod" && !c.DBTLSVerify {
		errs = append(errs, "en producción se debe validar el certificado de la base (DB_TLS_VERIFY=1)")
	}

	if len(errs) > 0 {
		return nil, errors.New("configuración inválida:\n  - " + strings.Join(errs, "\n  - "))
	}
	return c, nil
}

// TasaPermitida indica si un porcentaje mensual está en la lista configurada.
func (c *Config) TasaPermitida(pct float64) bool {
	for _, t := range c.TasasPermitidas {
		if t == pct {
			return true
		}
	}
	return false
}

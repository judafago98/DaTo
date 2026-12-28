// Package handlers es la capa HTTP: rutas, sesiones, permisos, plantillas y
// respuestas JSON. Las reglas de negocio viven en internal/services.
package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/judafago98/dato/internal/config"
	"github.com/judafago98/dato/internal/security"
	"github.com/judafago98/dato/internal/services"
	"github.com/judafago98/dato/web"
)

// App reúne lo que necesitan los controladores.
type App struct {
	Cfg       *config.Config
	Svc       *services.Servicio
	Ses       *security.Sesiones
	limLogin  *security.Limitador
	limPortal *security.Limitador
	archivos  fs.FS // raíz con templates/ y static/
	enVivo    bool  // en desarrollo las plantillas se leen del disco en cada petición
	tpl       map[string]*template.Template
	version   string
}

// Nueva prepara la aplicación y compila las plantillas.
func Nueva(cfg *config.Config, svc *services.Servicio) (*App, error) {
	a := &App{
		Cfg: cfg, Svc: svc,
		Ses:       security.NuevasSesiones(cfg.SessionKey, cfg.CSRFKey, cfg.CookieSecure),
		limLogin:  security.NuevoLimitador(cfg.RateLimitLogin.Intentos, cfg.RateLimitLogin.Ventana),
		limPortal: security.NuevoLimitador(cfg.RateLimitPortal.Intentos, cfg.RateLimitPortal.Ventana),
		archivos:  web.FS,
	}
	if cfg.EsDev() {
		if st, err := os.Stat("web/templates"); err == nil && st.IsDir() {
			a.archivos, a.enVivo = os.DirFS("web"), true
		}
	}
	var err error
	if a.tpl, err = a.compilar(); err != nil {
		return nil, err
	}
	// Huella de los archivos propios, para que el navegador no use una copia vieja tras un despliegue.
	h := sha256.New()
	for _, f := range []string{"static/css/app.css", "static/js/app.js"} {
		if b, err := fs.ReadFile(a.archivos, f); err == nil {
			h.Write(b)
		}
	}
	a.version = hex.EncodeToString(h.Sum(nil))[:10]
	return a, nil
}

func (a *App) compilar() (map[string]*template.Template, error) {
	paginas, err := fs.Glob(a.archivos, "templates/*.html")
	if err != nil {
		return nil, err
	}
	out := map[string]*template.Template{}
	for _, p := range paginas {
		nombre := strings.TrimPrefix(p, "templates/")
		if strings.HasPrefix(nombre, "_") {
			continue
		}
		t, err := template.New(nombre).Funcs(funciones).ParseFS(a.archivos, "templates/_*.html", p)
		if err != nil {
			return nil, fmt.Errorf("plantilla %s: %w", nombre, err)
		}
		out[nombre] = t
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Contexto de la petición
// ---------------------------------------------------------------------------

type claveCtx int

const (
	ctxSesion claveCtx = iota
	ctxUsuario
)

func sesionDe(r *http.Request) *security.Sesion {
	s, _ := r.Context().Value(ctxSesion).(*security.Sesion)
	return s
}

func usuarioDe(r *http.Request) *services.Usuario {
	u, _ := r.Context().Value(ctxUsuario).(*services.Usuario)
	return u
}

func (a *App) actor(r *http.Request) services.Actor {
	act := services.Actor{IP: security.IPCliente(r, a.Cfg.TrustedProxy)}
	if u := usuarioDe(r); u != nil {
		act.IDUsuario = u.ID
	}
	return act
}

func esAPI(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, "/api/") }

// ---------------------------------------------------------------------------
// Middleware
// ---------------------------------------------------------------------------

type respuesta struct {
	http.ResponseWriter
	estado int
}

func (w *respuesta) WriteHeader(c int) { w.estado = c; w.ResponseWriter.WriteHeader(c) }

// base aplica a todas las peticiones: recuperación de pánicos, cabeceras de
// seguridad, límite de tamaño del cuerpo y registro.
func (a *App) base(sig http.Handler) http.Handler {
	csp := "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'; object-src 'none'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ini := time.Now()
		rw := &respuesta{ResponseWriter: w, estado: 200}
		h := rw.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if a.Cfg.CookieSecure {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if !strings.HasPrefix(r.URL.Path, "/static/") {
			h.Set("Cache-Control", "no-store")
		}
		r.Body = http.MaxBytesReader(rw, r.Body, 1<<20)
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("pánico en la petición", "ruta", r.URL.Path, "error", fmt.Sprint(rec), "pila", string(debug.Stack()))
				a.errorPagina(rw, r, http.StatusInternalServerError, "Ocurrió un error interno. Intenta de nuevo.")
			}
			if !strings.HasPrefix(r.URL.Path, "/static/") && r.URL.Path != "/salud" {
				slog.Info("http", "metodo", r.Method, "ruta", r.URL.Path, "estado", rw.estado, "ms", time.Since(ini).Milliseconds(), "ip", security.IPCliente(r, a.Cfg.TrustedProxy))
			}
		}()
		sig.ServeHTTP(rw, r)
	})
}

// csrfOK valida el token en las peticiones que cambian datos.
func (a *App) csrfOK(w http.ResponseWriter, r *http.Request, s *security.Sesion) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	if a.Ses.CSRFValido(r, s) {
		return true
	}
	a.errorPagina(w, r, http.StatusForbidden, "La página estuvo abierta mucho tiempo. Recárgala e intenta de nuevo.")
	return false
}

type manejadorInterno func(w http.ResponseWriter, r *http.Request, u *services.Usuario)

// interno protege una ruta del equipo DaTo. modulo vacío significa "cualquier
// usuario interno con sesión"; de lo contrario exige permiso sobre el módulo.
func (a *App) interno(modulo string, h manejadorInterno) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s := a.Ses.Leer(r)
		if s == nil || s.Tipo != security.TipoUsuario {
			a.sinSesion(w, r)
			return
		}
		u, err := a.Svc.UsuarioPorID(r.Context(), s.ID)
		if err != nil {
			a.fallar(w, r, err)
			return
		}
		if u == nil {
			a.Ses.Cerrar(w)
			a.sinSesion(w, r)
			return
		}
		if !a.csrfOK(w, r, s) {
			return
		}
		if modulo != "" && !u.Puede(modulo) {
			a.errorPagina(w, r, http.StatusForbidden, "No tienes permiso para entrar a este módulo.")
			return
		}
		// Sesión deslizante: se renueva cuando va por la mitad, sin cambiar el token CSRF.
		if restante := time.Until(time.Unix(s.Expira, 0)); restante < a.Cfg.SessionTTL/2 {
			s.Expira = time.Now().Add(a.Cfg.SessionTTL).Unix()
			a.Ses.Escribir(w, s)
		}
		ctx := context.WithValue(r.Context(), ctxSesion, s)
		ctx = context.WithValue(ctx, ctxUsuario, u)
		h(w, r.WithContext(ctx), u)
	}
}

func (a *App) sinSesion(w http.ResponseWriter, r *http.Request) {
	if esAPI(r) {
		escribirJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "Tu sesión terminó. Vuelve a ingresar."})
		return
	}
	http.Redirect(w, r, "/ingresar", http.StatusSeeOther)
}

// ---------------------------------------------------------------------------
// Respuestas
// ---------------------------------------------------------------------------

func escribirJSON(w http.ResponseWriter, estado int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(estado)
	_ = json.NewEncoder(w).Encode(v)
}

func (a *App) responder(w http.ResponseWriter, datos any) {
	escribirJSON(w, http.StatusOK, map[string]any{"ok": true, "data": datos})
}

// fallar convierte un error en respuesta. Los errores de negocio se muestran
// tal cual; los demás se registran y al usuario le llega un mensaje genérico,
// sin detalles internos.
func (a *App) fallar(w http.ResponseWriter, r *http.Request, err error) {
	estado, msg := http.StatusInternalServerError, "Ocurrió un error interno. Intenta de nuevo."
	var grande *http.MaxBytesError
	switch {
	case errors.As(err, &grande):
		estado, msg = http.StatusRequestEntityTooLarge, "La información enviada es demasiado grande."
	default:
		if e, ok := services.ComoNegocio(err); ok {
			estado, msg = e.Estado, e.Msg
		} else {
			slog.Error("error interno", "ruta", r.URL.Path, "error", err.Error())
		}
	}
	a.errorPagina(w, r, estado, msg)
}

func (a *App) errorPagina(w http.ResponseWriter, r *http.Request, estado int, msg string) {
	if esAPI(r) {
		escribirJSON(w, estado, map[string]any{"ok": false, "error": msg})
		return
	}
	v := a.vista(r, "Aviso", "")
	v.D = map[string]any{"Estado": estado, "Mensaje": msg}
	w.WriteHeader(estado)
	a.pintar(w, "error.html", "publico", v)
}

func leerJSON(r *http.Request, v any) error {
	cuerpo, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(cuerpo, v); err != nil {
		return &services.ErrNegocio{Estado: http.StatusBadRequest, Msg: "Los datos enviados no son válidos. Revisa los campos numéricos."}
	}
	return nil
}

func idDeRuta(r *http.Request, nombre string) int64 {
	n, _ := strconv.ParseInt(r.PathValue(nombre), 10, 64)
	return n
}

// ---------------------------------------------------------------------------
// Plantillas
// ---------------------------------------------------------------------------

// Vista es lo que recibe toda plantilla.
type Vista struct {
	Titulo  string
	Modulo  string
	Usuario *services.Usuario
	Menu    []services.Modulo
	CSRF    string
	Version string
	Hoy     string
	Anio    int
	D       map[string]any
}

func (a *App) vista(r *http.Request, titulo, modulo string) *Vista {
	hoy := a.Svc.Hoy()
	v := &Vista{Titulo: titulo, Modulo: modulo, Version: a.version, Hoy: hoy.Format("2006-01-02"), Anio: hoy.Year(), D: map[string]any{}}
	s := sesionDe(r)
	if s == nil {
		s = a.Ses.Leer(r)
	}
	v.CSRF = a.Ses.TokenCSRF(s)
	if u := usuarioDe(r); u != nil {
		v.Usuario = u
		for _, m := range services.Modulos {
			if u.Puede(m.Interno) {
				v.Menu = append(v.Menu, m)
			}
		}
	}
	return v
}

func (a *App) pintar(w http.ResponseWriter, pagina, marco string, v *Vista) {
	tpls := a.tpl
	if a.enVivo {
		t, err := a.compilar()
		if err != nil {
			slog.Error("plantillas", "error", err.Error())
			http.Error(w, "Error de plantilla: "+err.Error(), http.StatusInternalServerError)
			return
		}
		tpls = t
	}
	t := tpls[pagina]
	if t == nil {
		http.Error(w, "plantilla no encontrada", http.StatusInternalServerError)
		return
	}
	var b strings.Builder
	if err := t.ExecuteTemplate(&b, marco, v); err != nil {
		slog.Error("plantilla", "pagina", pagina, "error", err.Error())
		http.Error(w, "Ocurrió un error interno.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, b.String())
}

func aFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int64:
		return float64(x)
	case int:
		return float64(x)
	case string:
		f, _ := strconv.ParseFloat(x, 64)
		return f
	}
	return 0
}

func aFecha(v any) string {
	switch x := v.(type) {
	case time.Time:
		if x.IsZero() {
			return "—"
		}
		return x.Format("2006-01-02")
	case *time.Time:
		if x == nil || x.IsZero() {
			return "—"
		}
		return x.Format("2006-01-02")
	case string:
		if x != "" {
			return x
		}
	}
	return "—"
}

var funciones = template.FuncMap{
	"cop":   func(v any) string { return services.FmtCOP(aFloat(v)) },
	"f":     aFloat,
	"fecha": aFecha,
	"fechaHora": func(v any) string {
		if t, ok := v.(time.Time); ok && !t.IsZero() {
			return t.Format("2006-01-02 15:04")
		}
		return "—"
	},
	// na replica la limpieza de la aplicación anterior: vacío o "0" se muestra como N/A.
	"na": func(v any) string {
		s, _ := v.(string)
		if s = strings.TrimSpace(s); s == "" || s == "0" {
			return "N/A"
		}
		return s
	},
	"limpio": func(v any) string {
		s, _ := v.(string)
		if s = strings.TrimSpace(s); s == "0" {
			return ""
		}
		return s
	},
	"pct":  func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) + "%" },
	"pct1": func(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) + "%" },
	"dec":  func(v float64) string { return strings.Replace(strconv.FormatFloat(v, 'f', 2, 64), ".", ",", 1) },
	"tasa": func(v float64) string { return strconv.FormatFloat(services.RedondearN(v*100, 2), 'f', -1, 64) + "%" },
	"neg":  func(v any) bool { return aFloat(v) < 0 },
	"pos":  func(v any) bool { return aFloat(v) > 0 },
	"abs": func(v any) float64 {
		x := aFloat(v)
		if x < 0 {
			return -x
		}
		return x
	},
	"resta": func(a, b any) float64 { return aFloat(a) - aFloat(b) },
	"primero": func(nombre string) string {
		if p := strings.Fields(nombre); len(p) > 0 {
			return p[0]
		}
		return nombre
	},
	"mapa": func(pares ...any) map[string]any {
		m := map[string]any{}
		for i := 0; i+1 < len(pares); i += 2 {
			k, _ := pares[i].(string)
			m[k] = pares[i+1]
		}
		return m
	},
}

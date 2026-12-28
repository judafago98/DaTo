// Package security agrupa sesiones, CSRF, contraseñas y límite de intentos.
package security

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// Tipos de sesión. El portal de clientes y el panel interno usan sesiones
// separadas: un cliente nunca puede llegar a una ruta interna.
const (
	TipoAnonimo = "a"
	TipoUsuario = "u"
	TipoCliente = "c"
)

const nombreCookie = "dato_sesion"

// Sesion es el contenido firmado de la cookie. No guarda datos sensibles:
// solo quién es, hasta cuándo vale y un identificador aleatorio que sirve
// para derivar el token CSRF.
type Sesion struct {
	Tipo   string `json:"t"`
	ID     int64  `json:"i,omitempty"`
	Expira int64  `json:"e"`
	Nonce  string `json:"n"`
}

// Valida indica si la sesión sigue vigente.
func (s *Sesion) Valida(ahora time.Time) bool {
	return s != nil && s.Nonce != "" && ahora.Unix() < s.Expira
}

// Sesiones firma y verifica las cookies de sesión.
type Sesiones struct {
	clave   []byte
	csrf    []byte
	segura  bool
	anonTTL time.Duration
}

// NuevasSesiones crea el gestor con las claves de firma.
func NuevasSesiones(claveSesion, claveCSRF []byte, cookieSegura bool) *Sesiones {
	return &Sesiones{clave: claveSesion, csrf: claveCSRF, segura: cookieSegura, anonTTL: 12 * time.Hour}
}

func nonce() string {
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		panic("sin fuente de aleatoriedad: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func (g *Sesiones) firmar(datos []byte) string {
	m := hmac.New(sha256.New, g.clave)
	m.Write(datos)
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// Leer devuelve la sesión de la petición, o nil si no hay una válida.
func (g *Sesiones) Leer(r *http.Request) *Sesion {
	c, err := r.Cookie(nombreCookie)
	if err != nil {
		return nil
	}
	cuerpo, firma, ok := strings.Cut(c.Value, ".")
	if !ok {
		return nil
	}
	datos, err := base64.RawURLEncoding.DecodeString(cuerpo)
	if err != nil {
		return nil
	}
	if !hmac.Equal([]byte(g.firmar(datos)), []byte(firma)) {
		return nil
	}
	var s Sesion
	if err := json.Unmarshal(datos, &s); err != nil {
		return nil
	}
	if !s.Valida(time.Now()) {
		return nil
	}
	return &s
}

// Escribir guarda la sesión en una cookie HttpOnly, SameSite=Lax y, en
// producción, Secure.
func (g *Sesiones) Escribir(w http.ResponseWriter, s *Sesion) {
	datos, _ := json.Marshal(s)
	valor := base64.RawURLEncoding.EncodeToString(datos) + "." + g.firmar(datos)
	http.SetCookie(w, &http.Cookie{
		Name:     nombreCookie,
		Value:    valor,
		Path:     "/",
		Expires:  time.Unix(s.Expira, 0),
		HttpOnly: true,
		Secure:   g.segura,
		SameSite: http.SameSiteLaxMode,
	})
}

// Nueva crea una sesión del tipo indicado. Siempre genera un identificador
// nuevo, de modo que al iniciar sesión cambia también el token CSRF.
func (g *Sesiones) Nueva(tipo string, id int64, duracion time.Duration) *Sesion {
	return &Sesion{Tipo: tipo, ID: id, Expira: time.Now().Add(duracion).Unix(), Nonce: nonce()}
}

// Anonima devuelve la sesión existente o crea una anónima (necesaria para
// proteger con CSRF los formularios de ingreso).
func (g *Sesiones) Anonima(w http.ResponseWriter, r *http.Request) *Sesion {
	if s := g.Leer(r); s != nil {
		return s
	}
	s := g.Nueva(TipoAnonimo, 0, g.anonTTL)
	g.Escribir(w, s)
	return s
}

// Cerrar elimina la cookie de sesión.
func (g *Sesiones) Cerrar(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     nombreCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   g.segura,
		SameSite: http.SameSiteLaxMode,
	})
}

// TokenCSRF deriva el token CSRF de la sesión.
func (g *Sesiones) TokenCSRF(s *Sesion) string {
	if s == nil {
		return ""
	}
	m := hmac.New(sha256.New, g.csrf)
	m.Write([]byte(s.Nonce))
	return hex.EncodeToString(m.Sum(nil))
}

// CSRFValido comprueba el token enviado en la cabecera X-CSRF-Token o en el
// campo de formulario csrf_token.
func (g *Sesiones) CSRFValido(r *http.Request, s *Sesion) bool {
	if s == nil {
		return false
	}
	enviado := r.Header.Get("X-CSRF-Token")
	if enviado == "" {
		enviado = r.PostFormValue("csrf_token")
	}
	esperado := g.TokenCSRF(s)
	return enviado != "" && hmac.Equal([]byte(enviado), []byte(esperado))
}

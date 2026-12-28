package security

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Limitador cuenta intentos por clave (por ejemplo IP + usuario) dentro de
// una ventana de tiempo. Vive en memoria: basta para un solo servidor y se
// reinicia con él.
type Limitador struct {
	mu       sync.Mutex
	maximo   int
	ventana  time.Duration
	intentos map[string]*registro
	ahora    func() time.Time
}

type registro struct {
	inicio time.Time
	n      int
}

// NuevoLimitador crea un limitador de "maximo" intentos por "ventana".
func NuevoLimitador(maximo int, ventana time.Duration) *Limitador {
	return &Limitador{maximo: maximo, ventana: ventana, intentos: map[string]*registro{}, ahora: time.Now}
}

// Permitir registra un intento y dice si todavía está dentro del límite.
// El segundo valor es cuánto falta para poder volver a intentar.
func (l *Limitador) Permitir(clave string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	ahora := l.ahora()
	if len(l.intentos) > 10000 {
		for k, r := range l.intentos {
			if ahora.Sub(r.inicio) > l.ventana {
				delete(l.intentos, k)
			}
		}
	}
	r, ok := l.intentos[clave]
	if !ok || ahora.Sub(r.inicio) > l.ventana {
		l.intentos[clave] = &registro{inicio: ahora, n: 1}
		return true, 0
	}
	r.n++
	if r.n > l.maximo {
		return false, l.ventana - ahora.Sub(r.inicio)
	}
	return true, 0
}

// Olvidar borra el conteo de una clave (se usa tras un ingreso correcto).
func (l *Limitador) Olvidar(clave string) {
	l.mu.Lock()
	delete(l.intentos, clave)
	l.mu.Unlock()
}

// IPCliente devuelve la IP real del visitante. Solo confía en la cabecera
// X-Forwarded-For cuando la conexión viene del proxy de confianza (Caddy en
// el mismo servidor); de lo contrario cualquiera podría falsificarla.
func IPCliente(r *http.Request, proxyConfiable string) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if proxyConfiable != "" && host == proxyConfiable {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			partes := strings.Split(xff, ",")
			// El último valor lo agregó nuestro proxy; los anteriores los pudo escribir el cliente.
			ip := strings.TrimSpace(partes[len(partes)-1])
			if net.ParseIP(ip) != nil {
				return ip
			}
		}
	}
	return host
}

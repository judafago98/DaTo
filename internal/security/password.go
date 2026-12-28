package security

import (
	"crypto/subtle"
	"errors"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

// costoBcrypt es el factor de trabajo. 12 tarda unas décimas de segundo en un
// servidor pequeño: imperceptible al entrar y costoso para quien intente
// adivinar contraseñas.
const costoBcrypt = 12

// ErrClaveDebil se devuelve cuando la contraseña nueva no cumple el mínimo.
var ErrClaveDebil = errors.New("la contraseña debe tener al menos 8 caracteres")

// HashClave genera el hash bcrypt de una contraseña.
func HashClave(clave string) (string, error) {
	if utf8.RuneCountInString(clave) < 8 {
		return "", ErrClaveDebil
	}
	if len(clave) > 72 {
		return "", errors.New("la contraseña no puede superar 72 caracteres")
	}
	h, err := bcrypt.GenerateFromPassword([]byte(clave), costoBcrypt)
	return string(h), err
}

// EsHash indica si el valor guardado ya es un hash bcrypt.
func EsHash(guardado string) bool {
	return strings.HasPrefix(guardado, "$2a$") || strings.HasPrefix(guardado, "$2b$") || strings.HasPrefix(guardado, "$2y$")
}

// VerificarClave compara la contraseña escrita con el valor guardado.
//
// La aplicación anterior guardaba las contraseñas en texto plano. Para no
// obligar a todos a cambiarla el mismo día, la primera vez que alguien entra
// con su contraseña antigua se acepta y el segundo valor devuelto indica que
// hay que reemplazarla por su hash.
func VerificarClave(guardado, escrita string) (ok bool, migrar bool) {
	if guardado == "" || escrita == "" {
		return false, false
	}
	if EsHash(guardado) {
		return bcrypt.CompareHashAndPassword([]byte(guardado), []byte(escrita)) == nil, false
	}
	if subtle.ConstantTimeCompare([]byte(guardado), []byte(escrita)) == 1 {
		return true, true
	}
	return false, false
}

// hashSenuelo se usa para gastar el mismo tiempo cuando el usuario no existe,
// de modo que el tiempo de respuesta no revele qué usuarios son reales.
var hashSenuelo, _ = bcrypt.GenerateFromPassword([]byte("dato-senuelo-sin-uso"), costoBcrypt)

// GastarTiempo ejecuta una comparación bcrypt descartable.
func GastarTiempo(escrita string) {
	_ = bcrypt.CompareHashAndPassword(hashSenuelo, []byte(escrita))
}

// HashClaveHeredada cifra una contraseña que ya existía en texto plano, sin
// exigirle el largo mínimo de las nuevas (no se le puede pedir al usuario que
// la cambie en mitad del ingreso).
func HashClaveHeredada(clave string) (string, error) {
	if clave == "" || len(clave) > 72 {
		return "", errors.New("contraseña heredada no cifrable")
	}
	h, err := bcrypt.GenerateFromPassword([]byte(clave), costoBcrypt)
	return string(h), err
}

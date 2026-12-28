// Package web contiene las plantillas y los archivos estáticos, que se
// incrustan en el binario para desplegar un solo archivo.
package web

import "embed"

// El prefijo "all:" es necesario: sin él no se incrustan los archivos que
// empiezan por guion bajo (las plantillas base).
//
//go:embed all:templates static
var FS embed.FS

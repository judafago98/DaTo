package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/judafago98/dato/internal/db"
	"github.com/judafago98/dato/internal/security"
)

// Modulo describe una pantalla del sistema interno.
type Modulo struct {
	Interno   string
	Visible   string
	Ruta      string
	Icono     string
	SoloAdmin bool
}

// Modulos es el menú, en el orden de la aplicación anterior. Los que eran
// solo para administradores lo siguen siendo.
var Modulos = []Modulo{
	{"simulador", "Cotizador y simulación", "/simulador", "calculator", false},
	{"inventario", "Inventario", "/inventario", "boxes", false},
	{"clientes", "Clientes", "/clientes", "users", false},
	{"ventas", "Registro de ventas", "/ventas", "edit", false},
	{"pagos", "Caja y recaudos", "/caja", "money bill alternate", false},
	{"vencimientos", "Cartera y vencimientos", "/cartera", "clock", false},
	{"notificar", "Notificaciones", "/notificaciones", "whatsapp", false},
	{"historial", "Historial y anulaciones", "/historial", "history", true},
	{"egresos", "Egresos", "/egresos", "sign out", true},
	{"flujo", "Socios y fondo externo", "/socios", "handshake", true},
	{"reportes", "Reportes", "/reportes", "chart bar", true},
	{"config_roles", "Usuarios y configuración", "/configuracion", "cog", true},
}

// Usuario es un usuario interno con sus permisos ya resueltos.
type Usuario struct {
	ID      int64
	Usuario string
	Nombre  string
	Rol     string
	Activo  bool
	Admin   bool
	Modulos map[string]bool
}

// Puede indica si el usuario puede entrar a un módulo.
func (u *Usuario) Puede(modulo string) bool {
	if u == nil {
		return false
	}
	for _, m := range Modulos {
		if m.Interno == modulo {
			if m.SoloAdmin {
				return u.Admin
			}
			return u.Admin || u.Modulos[modulo]
		}
	}
	return false
}

// EsRolAdmin replica la regla original: rol "Admin" o "Administrador".
func EsRolAdmin(rol string) bool { return rol == "Admin" || rol == "Administrador" }

func (s *Servicio) armarUsuario(ctx context.Context, f db.Fila) (*Usuario, error) {
	u := &Usuario{ID: f.I("id_usuario"), Usuario: f.S("username"), Nombre: f.S("nombre_completo"), Rol: f.S("rol"), Activo: f.B("activo"), Modulos: map[string]bool{}}
	u.Admin = EsRolAdmin(u.Rol)
	if !u.Admin {
		filas, err := db.Todas(ctx, s.DB.SQL, `
			SELECT m.nombre_interno FROM Modulos_Sistema m
			JOIN Permisos_Rol p ON m.id_modulo = p.id_modulo JOIN Roles r ON p.id_role = r.id_role
			WHERE r.nombre_rol = ?`, u.Rol)
		if err != nil {
			return nil, err
		}
		for _, m := range filas {
			u.Modulos[m.S("nombre_interno")] = true
		}
	}
	return u, nil
}

// UsuarioPorID carga un usuario activo con sus permisos. Devuelve nil si no
// existe o está desactivado, de modo que su sesión deja de servir enseguida.
func (s *Servicio) UsuarioPorID(ctx context.Context, id int64) (*Usuario, error) {
	f, err := db.Una(ctx, s.DB.SQL, `SELECT id_usuario, username, nombre_completo, rol, activo FROM Usuarios WHERE id_usuario = ?`, id)
	if err != nil || f == nil || !f.B("activo") {
		return nil, err
	}
	return s.armarUsuario(ctx, f)
}

// ErrCredenciales es el error único de inicio de sesión: no distingue si
// falló el usuario o la contraseña.
var ErrCredenciales = errors.New("usuario o contraseña incorrectos")

// Autenticar valida usuario y contraseña. Las contraseñas que todavía estén
// en texto plano se aceptan una vez y se guardan cifradas en ese momento.
func (s *Servicio) Autenticar(ctx context.Context, usuario, clave string) (*Usuario, error) {
	usuario = limpiar(usuario, 60)
	f, err := db.Una(ctx, s.DB.SQL, `SELECT id_usuario, username, password_hash, nombre_completo, rol, activo FROM Usuarios WHERE username = ?`, usuario)
	if err != nil {
		return nil, err
	}
	if f == nil || usuario == "" {
		security.GastarTiempo(clave)
		return nil, ErrCredenciales
	}
	ok, migrar := security.VerificarClave(f.S("password_hash"), clave)
	if !ok || !f.B("activo") {
		return nil, ErrCredenciales
	}
	if migrar {
		// La contraseña heredada puede ser más corta que el mínimo nuevo: se cifra igual.
		if hash, err := security.HashClaveHeredada(clave); err == nil {
			_, _ = s.DB.SQL.ExecContext(ctx, `UPDATE Usuarios SET password_hash = ? WHERE id_usuario = ?`, hash, f.I("id_usuario"))
		}
	}
	return s.armarUsuario(ctx, f)
}

// Usuarios lista todos los usuarios internos.
func (s *Servicio) Usuarios(ctx context.Context) ([]db.Fila, error) {
	return db.Todas(ctx, s.DB.SQL, `SELECT id_usuario, username, nombre_completo, rol, activo FROM Usuarios ORDER BY activo DESC, nombre_completo ASC`)
}

// Roles lista los cargos.
func (s *Servicio) Roles(ctx context.Context) ([]db.Fila, error) {
	return db.Todas(ctx, s.DB.SQL, `SELECT id_role, nombre_rol FROM Roles ORDER BY nombre_rol ASC`)
}

func (s *Servicio) rolExiste(ctx context.Context, q db.Q, rol string) (bool, error) {
	f, err := db.Una(ctx, q, `SELECT id_role FROM Roles WHERE nombre_rol = ?`, rol)
	return f != nil, err
}

// CrearUsuario crea un empleado con la contraseña cifrada.
func (s *Servicio) CrearUsuario(ctx context.Context, a Actor, usuario, clave, nombre, rol string) error {
	usuario, nombre, rol = limpiar(usuario, 60), limpiar(nombre, 150), limpiar(rol, 60)
	if usuario == "" || nombre == "" || strings.ContainsAny(usuario, " \t") {
		return invalido("Escribe el usuario (sin espacios) y el nombre del empleado.")
	}
	if ok, err := s.rolExiste(ctx, s.DB.SQL, rol); err != nil {
		return err
	} else if !ok {
		return invalido("Selecciona un cargo válido.")
	}
	hash, err := security.HashClave(clave)
	if err != nil {
		return invalido("La contraseña debe tener entre 8 y 72 caracteres.")
	}
	if _, err := s.DB.SQL.ExecContext(ctx, `INSERT INTO Usuarios (username, password_hash, nombre_completo, rol, activo) VALUES (?, ?, ?, ?, 1)`, usuario, hash, nombre, rol); err != nil {
		if db.EsDuplicado(err) {
			return conflicto("El usuario ya existe.")
		}
		return err
	}
	return s.Auditar(ctx, a, "USUARIO CREADO", fmt.Sprintf("Creó el usuario %s con cargo %s", usuario, rol))
}

// quedaOtroAdmin indica si, sin contar a este usuario, sigue habiendo un
// administrador activo. Evita dejar el sistema sin quién lo administre.
func quedaOtroAdmin(ctx context.Context, tx *sql.Tx, idUsuario int64) (bool, error) {
	f, err := db.Una(ctx, tx, `SELECT COUNT(*) AS n FROM Usuarios WHERE activo = 1 AND rol IN ('Admin', 'Administrador') AND id_usuario != ?`, idUsuario)
	if err != nil {
		return false, err
	}
	return f.I("n") > 0, nil
}

// CambiarRol cambia el cargo de un empleado.
func (s *Servicio) CambiarRol(ctx context.Context, a Actor, idUsuario int64, rol string) error {
	rol = limpiar(rol, 60)
	return s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if ok, err := s.rolExiste(ctx, tx, rol); err != nil {
			return err
		} else if !ok {
			return invalido("Selecciona un cargo válido.")
		}
		u, err := db.Una(ctx, tx, `SELECT username, rol FROM Usuarios WHERE id_usuario = ? FOR UPDATE`, idUsuario)
		if err != nil {
			return err
		}
		if u == nil {
			return noExiste("El usuario no existe.")
		}
		if EsRolAdmin(u.S("rol")) && !EsRolAdmin(rol) {
			if ok, err := quedaOtroAdmin(ctx, tx, idUsuario); err != nil {
				return err
			} else if !ok {
				return conflicto("Es el único administrador activo. Nombra primero a otro administrador.")
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE Usuarios SET rol = ? WHERE id_usuario = ?`, rol, idUsuario); err != nil {
			return err
		}
		return s.auditar(ctx, tx, a, "CARGO CAMBIADO", fmt.Sprintf("Cambió el cargo de %s de %s a %s", u.S("username"), u.S("rol"), rol))
	})
}

// CambiarClave pone una contraseña nueva, cifrada.
func (s *Servicio) CambiarClave(ctx context.Context, a Actor, idUsuario int64, clave string) error {
	hash, err := security.HashClave(clave)
	if err != nil {
		return invalido("La contraseña debe tener entre 8 y 72 caracteres.")
	}
	res, err := s.DB.SQL.ExecContext(ctx, `UPDATE Usuarios SET password_hash = ? WHERE id_usuario = ?`, hash, idUsuario)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return noExiste("El usuario no existe.")
	}
	return s.Auditar(ctx, a, "CLAVE CAMBIADA", fmt.Sprintf("Cambió la contraseña del usuario %d", idUsuario))
}

// ActivarUsuario activa o desactiva un usuario. Un usuario desactivado no
// puede entrar y su sesión abierta deja de servir.
func (s *Servicio) ActivarUsuario(ctx context.Context, a Actor, idUsuario int64, activo bool) error {
	if !activo && idUsuario == a.IDUsuario {
		return conflicto("No puedes desactivar tu propio usuario.")
	}
	return s.DB.Tx(ctx, func(tx *sql.Tx) error {
		u, err := db.Una(ctx, tx, `SELECT username, rol FROM Usuarios WHERE id_usuario = ? FOR UPDATE`, idUsuario)
		if err != nil {
			return err
		}
		if u == nil {
			return noExiste("El usuario no existe.")
		}
		if !activo && EsRolAdmin(u.S("rol")) {
			if ok, err := quedaOtroAdmin(ctx, tx, idUsuario); err != nil {
				return err
			} else if !ok {
				return conflicto("Es el único administrador activo.")
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE Usuarios SET activo = ? WHERE id_usuario = ?`, activo, idUsuario); err != nil {
			return err
		}
		accion := "USUARIO DESACTIVADO"
		if activo {
			accion = "USUARIO ACTIVADO"
		}
		return s.auditar(ctx, tx, a, accion, "Usuario "+u.S("username"))
	})
}

// CrearRol crea un cargo nuevo.
func (s *Servicio) CrearRol(ctx context.Context, a Actor, nombre string) error {
	nombre = limpiar(nombre, 60)
	if nombre == "" {
		return invalido("Escribe el nombre del cargo.")
	}
	if ok, err := s.rolExiste(ctx, s.DB.SQL, nombre); err != nil {
		return err
	} else if ok {
		return conflicto("Ese cargo ya existe.")
	}
	if _, err := s.DB.SQL.ExecContext(ctx, `INSERT INTO Roles (nombre_rol) VALUES (?)`, nombre); err != nil {
		if db.EsDuplicado(err) {
			return conflicto("Ese cargo ya existe.")
		}
		return err
	}
	return s.Auditar(ctx, a, "CARGO CREADO", "Creó el cargo "+nombre)
}

// PermisoModulo es un módulo con la marca de si un cargo lo tiene.
type PermisoModulo struct {
	ID        int64
	Interno   string
	Visible   string
	Activo    bool
	SoloAdmin bool
}

// PermisosDeRol devuelve todos los módulos y cuáles tiene el cargo.
func (s *Servicio) PermisosDeRol(ctx context.Context, rol string) ([]PermisoModulo, error) {
	filas, err := db.Todas(ctx, s.DB.SQL, `
		SELECT m.id_modulo, m.nombre_interno, m.nombre_visible,
			EXISTS (SELECT 1 FROM Permisos_Rol p JOIN Roles r ON p.id_role = r.id_role WHERE p.id_modulo = m.id_modulo AND r.nombre_rol = ?) AS activo
		FROM Modulos_Sistema m ORDER BY m.id_modulo ASC`, rol)
	if err != nil {
		return nil, err
	}
	soloAdmin := map[string]bool{}
	for _, m := range Modulos {
		soloAdmin[m.Interno] = m.SoloAdmin
	}
	out := make([]PermisoModulo, 0, len(filas))
	for _, f := range filas {
		out = append(out, PermisoModulo{ID: f.I("id_modulo"), Interno: f.S("nombre_interno"), Visible: f.S("nombre_visible"), Activo: f.B("activo"), SoloAdmin: soloAdmin[f.S("nombre_interno")]})
	}
	return out, nil
}

// GuardarPermisos reemplaza los módulos de un cargo, en una transacción.
func (s *Servicio) GuardarPermisos(ctx context.Context, a Actor, rol string, idsModulo []int64) error {
	return s.DB.Tx(ctx, func(tx *sql.Tx) error {
		r, err := db.Una(ctx, tx, `SELECT id_role FROM Roles WHERE nombre_rol = ? FOR UPDATE`, rol)
		if err != nil {
			return err
		}
		if r == nil {
			return noExiste("El cargo no existe.")
		}
		idRol := r.I("id_role")
		if _, err := tx.ExecContext(ctx, `DELETE FROM Permisos_Rol WHERE id_role = ?`, idRol); err != nil {
			return err
		}
		for _, id := range idsModulo {
			m, err := db.Una(ctx, tx, `SELECT id_modulo FROM Modulos_Sistema WHERE id_modulo = ?`, id)
			if err != nil {
				return err
			}
			if m == nil {
				return invalido("Uno de los módulos no existe.")
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO Permisos_Rol (id_role, id_modulo) VALUES (?, ?)`, idRol, id); err != nil {
				return err
			}
		}
		return s.auditar(ctx, tx, a, "PERMISOS GUARDADOS", fmt.Sprintf("Actualizó los permisos del cargo %s (%d módulos)", rol, len(idsModulo)))
	})
}

// ---------------------------------------------------------------------------
// Configuración editable: la llave de pago que ven los clientes.
// ---------------------------------------------------------------------------

// LlavePago son los datos de pago que se muestran en el portal.
type LlavePago struct {
	Llave       string
	Titular     string
	Nota        string
	Actualizada time.Time
}

// Visible indica si hay una llave para mostrar.
func (l *LlavePago) Visible() bool { return l != nil && l.Llave != "" }

// LlaveDePago lee la llave vigente.
func (s *Servicio) LlaveDePago(ctx context.Context) (*LlavePago, error) {
	filas, err := db.Todas(ctx, s.DB.SQL, `SELECT clave, valor, actualizado_en FROM Configuracion WHERE clave IN ('llave_pago', 'llave_pago_titular', 'llave_pago_nota')`)
	if err != nil {
		return nil, err
	}
	l := &LlavePago{}
	for _, f := range filas {
		switch f.S("clave") {
		case "llave_pago":
			l.Llave, l.Actualizada = f.S("valor"), f.T("actualizado_en")
		case "llave_pago_titular":
			l.Titular = f.S("valor")
		case "llave_pago_nota":
			l.Nota = f.S("valor")
		}
	}
	return l, nil
}

// GuardarLlaveDePago actualiza la llave. Dejarla vacía la oculta del portal.
func (s *Servicio) GuardarLlaveDePago(ctx context.Context, a Actor, llave, titular, nota string) error {
	valores := map[string]string{"llave_pago": limpiar(llave, 120), "llave_pago_titular": limpiar(titular, 120), "llave_pago_nota": limpiar(nota, 255)}
	return s.DB.Tx(ctx, func(tx *sql.Tx) error {
		for _, clave := range []string{"llave_pago", "llave_pago_titular", "llave_pago_nota"} {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO Configuracion (clave, valor, actualizado_en, actualizado_por) VALUES (?, ?, NOW(), ?)
				ON DUPLICATE KEY UPDATE valor = VALUES(valor), actualizado_en = NOW(), actualizado_por = VALUES(actualizado_por)`, clave, valores[clave], a.IDUsuario); err != nil {
				return err
			}
		}
		return s.auditar(ctx, tx, a, "LLAVE DE PAGO ACTUALIZADA", "Cambió la llave de pago que ven los clientes")
	})
}

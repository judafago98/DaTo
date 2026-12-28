package services

import (
	"context"
	"fmt"
	"strings"

	"github.com/judafago98/dato/internal/db"
)

// CiudadesColombia es la lista de ciudades del formulario de clientes.
var CiudadesColombia = []string{"Bogotá", "Medellín", "Cali", "Barranquilla", "Cartagena", "Bucaramanga", "Cúcuta", "Pereira", "Santa Marta", "Ibagué", "Pasto", "Manizales", "Neiva", "Villavicencio", "Armenia", "Valledupar", "Montería", "Sincelejo", "Popayán", "Tunja", "Riohacha", "Florencia", "Quibdó", "Arauca", "Yopal", "Leticia", "San Andrés"}

// ClienteEntrada son los datos del formulario de clientes.
type ClienteEntrada struct {
	Documento string `json:"documento"`
	Nombre    string `json:"nombre"`
	Telefono  string `json:"telefono"`
	Correo    string `json:"correo"`
	Ciudad    string `json:"ciudad"`
	Barrio    string `json:"barrio"`
	Direccion string `json:"direccion"`
	Empresa   string `json:"empresa"`
}

func (c *ClienteEntrada) validar() error {
	c.Documento = strings.ReplaceAll(limpiar(c.Documento, 30), " ", "")
	c.Nombre = limpiar(c.Nombre, 150)
	c.Telefono, c.Correo = limpiar(c.Telefono, 30), limpiar(c.Correo, 150)
	c.Ciudad, c.Barrio = limpiar(c.Ciudad, 100), limpiar(c.Barrio, 100)
	c.Direccion, c.Empresa = limpiar(c.Direccion, 200), limpiar(c.Empresa, 150)
	if c.Documento == "" || c.Nombre == "" {
		return invalido("La cédula y el nombre son obligatorios.")
	}
	if c.Correo != "" && !strings.Contains(c.Correo, "@") {
		return invalido("El correo no parece válido.")
	}
	return nil
}

// Clientes lista el directorio con créditos activos y total pagado (LTV).
func (s *Servicio) Clientes(ctx context.Context) ([]db.Fila, error) {
	return db.Todas(ctx, s.DB.SQL, `
		SELECT c.id_cliente, c.documento, c.nombre_completo, c.telefono, c.fecha_registro,
			c.direccion, c.barrio, c.ciudad, c.correo, c.empresa,
			(SELECT COUNT(id_credito) FROM Creditos WHERE id_cliente = c.id_cliente AND estado = 'Activo' AND anulado = 0) AS activos,
			(SELECT IFNULL(SUM(p.monto_recibido), 0) FROM Pagos p JOIN Creditos cr ON p.id_credito = cr.id_credito
				WHERE cr.id_cliente = c.id_cliente AND p.anulado = 0 AND cr.anulado = 0
				AND p.motivo_ingreso NOT IN ('Cruce Retoma Bodega', 'Ingreso Retoma Bodega', 'Venta de Cartera a Externo')) AS ltv
		FROM Clientes c
		ORDER BY c.fecha_registro DESC, c.id_cliente DESC`)
}

// ClientePorID devuelve un cliente del directorio.
func (s *Servicio) ClientePorID(ctx context.Context, id int64) (db.Fila, error) {
	return db.Una(ctx, s.DB.SQL, `SELECT id_cliente, documento, nombre_completo, telefono, fecha_registro, direccion, barrio, ciudad, correo, empresa FROM Clientes WHERE id_cliente = ?`, id)
}

// ClientePorDocumento busca un cliente por su cédula exacta (portal).
func (s *Servicio) ClientePorDocumento(ctx context.Context, documento string) (db.Fila, error) {
	documento = strings.ReplaceAll(limpiar(documento, 30), " ", "")
	if documento == "" {
		return nil, nil
	}
	return db.Una(ctx, s.DB.SQL, `SELECT id_cliente, documento, nombre_completo FROM Clientes WHERE documento = ? LIMIT 1`, documento)
}

// HistorialCliente son los movimientos de un cliente, del más reciente al más antiguo.
func (s *Servicio) HistorialCliente(ctx context.Context, idCliente int64) ([]db.Fila, error) {
	return db.Todas(ctx, s.DB.SQL, `
		SELECT p.fecha_pago, p.monto_recibido, p.tipo_pago, p.motivo_ingreso, p.id_credito, cb.nombre_cuenta, u.nombre_completo AS cajero
		FROM Pagos p JOIN Creditos cr ON p.id_credito = cr.id_credito
		LEFT JOIN Cuentas_Bancarias cb ON p.id_cuenta = cb.id_cuenta
		LEFT JOIN Usuarios u ON p.id_usuario_registro = u.id_usuario
		WHERE cr.id_cliente = ? AND p.anulado = 0 AND cr.anulado = 0 AND p.motivo_ingreso NOT IN ('Venta de Cartera a Externo')
		ORDER BY p.fecha_pago DESC, p.id_pago DESC`, idCliente)
}

// CrearCliente registra un cliente nuevo.
func (s *Servicio) CrearCliente(ctx context.Context, a Actor, in *ClienteEntrada) (int64, error) {
	if err := in.validar(); err != nil {
		return 0, err
	}
	res, err := s.DB.SQL.ExecContext(ctx, `
		INSERT INTO Clientes (documento, nombre_completo, telefono, direccion, barrio, ciudad, correo, empresa, fecha_registro, id_usuario_registro)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.Documento, in.Nombre, in.Telefono, in.Direccion, in.Barrio, in.Ciudad, in.Correo, in.Empresa, s.Hoy().Format("2006-01-02"), a.IDUsuario)
	if err != nil {
		if db.EsDuplicado(err) {
			return 0, conflicto("Ya existe un cliente con esta cédula.")
		}
		return 0, err
	}
	id, _ := res.LastInsertId()
	_ = s.Auditar(ctx, a, "CLIENTE CREADO", fmt.Sprintf("Creó el cliente %s (C.C. %s)", in.Nombre, in.Documento))
	return id, nil
}

// EditarCliente actualiza los datos de un cliente.
func (s *Servicio) EditarCliente(ctx context.Context, a Actor, id int64, in *ClienteEntrada) error {
	if err := in.validar(); err != nil {
		return err
	}
	res, err := s.DB.SQL.ExecContext(ctx, `
		UPDATE Clientes SET documento=?, nombre_completo=?, telefono=?, correo=?, ciudad=?, barrio=?, direccion=?, empresa=? WHERE id_cliente=?`,
		in.Documento, in.Nombre, in.Telefono, in.Correo, in.Ciudad, in.Barrio, in.Direccion, in.Empresa, id)
	if err != nil {
		if db.EsDuplicado(err) {
			return conflicto("Esa cédula ya está registrada a nombre de otro cliente.")
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if f, _ := s.ClientePorID(ctx, id); f == nil {
			return noExiste("El cliente no existe.")
		}
	}
	return s.Auditar(ctx, a, "CLIENTE EDITADO", fmt.Sprintf("Actualizó los datos del cliente %d (%s)", id, in.Nombre))
}

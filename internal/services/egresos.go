package services

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/judafago98/dato/internal/db"
)

// TiposDeSalida son las categorías que se pueden registrar hoy. "Pago a
// Proveedor de Mercancía" se retiró (decisión 10): la mercancía ya descuenta
// la caja cuando se ingresa al inventario.
var TiposDeSalida = []string{TipoGastoOperativo, TipoGastoCadena}

// ComisionesPendientes lista las comisiones por pagar. Se reconocen por su
// tipo de gasto y no por el texto de la descripción.
func (s *Servicio) ComisionesPendientes(ctx context.Context) ([]db.Fila, error) {
	return db.Todas(ctx, s.DB.SQL, `
		SELECT id_gasto, descripcion, monto, vendedor, id_credito
		FROM Gastos_Operativos
		WHERE anulado = 0 AND estado_pago = 'Por Pagar' AND tipo_gasto = 'Gasto Operativo'
		ORDER BY id_gasto ASC`)
}

// PagarComision liquida una comisión y la descuenta de la caja general.
func (s *Servicio) PagarComision(ctx context.Context, a Actor, idGasto int64, fecha string) error {
	f, err := s.parseFecha(fecha, "pago")
	if err != nil {
		return err
	}
	if f.After(s.Hoy()) {
		return invalido("La fecha del pago no puede ser futura.")
	}
	return s.DB.Tx(ctx, func(tx *sql.Tx) error {
		g, err := db.Una(ctx, tx, `SELECT id_gasto, monto, id_credito, estado_pago, anulado, tipo_gasto, vendedor FROM Gastos_Operativos WHERE id_gasto = ? FOR UPDATE`, idGasto)
		if err != nil {
			return err
		}
		if g == nil || g.B("anulado") || g.S("tipo_gasto") != TipoGastoComision {
			return noExiste("La comisión no existe.")
		}
		if g.S("estado_pago") != "Por Pagar" {
			return conflicto("Esta comisión ya estaba pagada.")
		}
		val := g.F("monto")
		if err := moverCajaGeneral(ctx, tx, -val); err != nil {
			return err
		}
		dia := f.Format("2006-01-02")
		if _, err := tx.ExecContext(ctx, `UPDATE Gastos_Operativos SET estado_pago = 'Pagado', fecha_gasto = ? WHERE id_gasto = ?`, dia, idGasto); err != nil {
			return err
		}
		if !g.Nulo("id_credito") {
			if _, err := tx.ExecContext(ctx, `UPDATE Creditos SET estado_comision = 'Pagada', fecha_pago_comision = ? WHERE id_credito = ?`, dia, g.I("id_credito")); err != nil {
				return err
			}
		}
		return s.auditar(ctx, tx, a, "COMISION PAGADA", fmt.Sprintf("Liquidó comisión a %s por %s (gasto %d)", g.S("vendedor"), FmtCOP(val), idGasto))
	})
}

// GastoEntrada son los datos de una salida de caja.
type GastoEntrada struct {
	Tipo        string  `json:"tipo"`
	Descripcion string  `json:"descripcion"`
	Monto       float64 `json:"monto"`
	Fecha       string  `json:"fecha"`
}

// RegistrarGasto guarda una salida de dinero y la descuenta de la caja general.
func (s *Servicio) RegistrarGasto(ctx context.Context, a Actor, in *GastoEntrada) (int64, error) {
	in.Descripcion = limpiar(in.Descripcion, 255)
	if !contiene(TiposDeSalida, in.Tipo) {
		return 0, invalido("Selecciona la categoría de la salida.")
	}
	if in.Descripcion == "" {
		return 0, invalido("Escribe el detalle de la salida.")
	}
	if in.Monto <= 0 || !esEntero(in.Monto) {
		return 0, invalido("El valor debe ser mayor a cero, en pesos sin decimales.")
	}
	f, err := s.parseFecha(in.Fecha, "salida")
	if err != nil {
		return 0, err
	}
	if f.After(s.Hoy()) {
		return 0, invalido("La fecha de la salida no puede ser futura.")
	}
	var id int64
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO Gastos_Operativos (descripcion, monto, fecha_gasto, estado_pago, id_usuario_registro, tipo_gasto) VALUES (?, ?, ?, 'Pagado', ?, ?)`,
			in.Descripcion, in.Monto, f.Format("2006-01-02"), a.IDUsuario, in.Tipo)
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		if err := moverCajaGeneral(ctx, tx, -in.Monto); err != nil {
			return err
		}
		return s.auditar(ctx, tx, a, "GASTO REGISTRADO", fmt.Sprintf("Salió %s por %s", FmtCOP(in.Monto), in.Descripcion))
	})
	return id, err
}

// AnularGasto deshace una salida de caja registrada por error: el dinero
// vuelve a la caja general y el registro queda marcado, sin borrarse.
func (s *Servicio) AnularGasto(ctx context.Context, a Actor, idGasto int64) error {
	return s.DB.Tx(ctx, func(tx *sql.Tx) error {
		g, err := db.Una(ctx, tx, `SELECT id_gasto, monto, descripcion, estado_pago, anulado, tipo_gasto FROM Gastos_Operativos WHERE id_gasto = ? FOR UPDATE`, idGasto)
		if err != nil {
			return err
		}
		if g == nil {
			return noExiste("La salida no existe.")
		}
		if g.B("anulado") {
			return conflicto("Esta salida ya estaba anulada.")
		}
		switch g.S("tipo_gasto") {
		case TipoGastoOperativo, TipoGastoCadena, TipoGastoProveedor:
		default:
			return conflicto("Las comisiones y los pagos a socios no se anulan desde aquí: hacen parte de una venta o de un pago a socio.")
		}
		if g.S("estado_pago") == "Pagado" {
			if err := moverCajaGeneral(ctx, tx, g.F("monto")); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE Gastos_Operativos SET anulado = 1, anulado_por = ?, anulado_en = NOW() WHERE id_gasto = ?`, a.IDUsuario, idGasto); err != nil {
			return err
		}
		return s.auditar(ctx, tx, a, "GASTO ANULADO", fmt.Sprintf("Anuló la salida %d (%s) y volvieron a caja %s", idGasto, g.S("descripcion"), FmtCOP(g.F("monto"))))
	})
}

// HistorialComisiones lista las comisiones ya pagadas.
func (s *Servicio) HistorialComisiones(ctx context.Context) ([]db.Fila, error) {
	return db.Todas(ctx, s.DB.SQL, `
		SELECT g.id_gasto, g.fecha_gasto, g.vendedor, g.descripcion, g.monto, u.nombre_completo AS usuario
		FROM Gastos_Operativos g LEFT JOIN Usuarios u ON g.id_usuario_registro = u.id_usuario
		WHERE g.anulado = 0 AND g.estado_pago = 'Pagado' AND g.tipo_gasto = 'Gasto Operativo'
		ORDER BY g.fecha_gasto DESC, g.id_gasto DESC`)
}

// HistorialGastos lista las demás salidas de caja.
func (s *Servicio) HistorialGastos(ctx context.Context) ([]db.Fila, error) {
	return db.Todas(ctx, s.DB.SQL, `
		SELECT g.id_gasto, g.fecha_gasto, g.tipo_gasto, g.descripcion, g.monto, u.nombre_completo AS usuario
		FROM Gastos_Operativos g LEFT JOIN Usuarios u ON g.id_usuario_registro = u.id_usuario
		WHERE g.anulado = 0 AND g.estado_pago = 'Pagado' AND IFNULL(g.tipo_gasto, '') != 'Gasto Operativo'
		ORDER BY g.fecha_gasto DESC, g.id_gasto DESC`)
}

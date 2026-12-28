package services

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/judafago98/dato/internal/db"
)

// ResumenSocios son las cifras de la pestaña de deudas a socios.
type ResumenSocios struct {
	Deudas        []db.Fila
	SumaBolsillos float64
	DeudaTotal    float64
}

// Socios lista las deudas de fondeo con sus totales.
func (s *Servicio) Socios(ctx context.Context) (*ResumenSocios, error) {
	filas, err := db.Todas(ctx, s.DB.SQL, `
		SELECT id_deuda, prestamista, monto_prestado, monto_total_pagar, saldo_pendiente, fecha_prestamo
		FROM Deudas_Fondeo ORDER BY fecha_prestamo DESC, id_deuda DESC`)
	if err != nil {
		return nil, err
	}
	r := &ResumenSocios{Deudas: filas}
	for _, f := range filas {
		r.DeudaTotal += f.F("saldo_pendiente")
	}
	cap, err := db.Una(ctx, s.DB.SQL, `SELECT IFNULL(SUM(saldo_actual), 0) AS cap FROM Bolsas_Capital`)
	if err != nil {
		return nil, err
	}
	r.SumaBolsillos = cap.F("cap")
	return r, nil
}

// FondeoEntrada son los datos de una inversión recibida de un socio.
type FondeoEntrada struct {
	Prestamista string  `json:"prestamista"`
	Invertido   float64 `json:"invertido"`
	Retorno     float64 `json:"retorno"`
	Fecha       string  `json:"fecha"`
	IDCuenta    int64   `json:"id_cuenta"`
	CuentaNueva string  `json:"cuenta_nueva"`
}

// RegistrarFondeo guarda la deuda con el socio y crea su bolsillo.
func (s *Servicio) RegistrarFondeo(ctx context.Context, a Actor, in *FondeoEntrada) (int64, error) {
	in.Prestamista = limpiar(in.Prestamista, 120)
	if in.Prestamista == "" {
		return 0, invalido("Escribe el nombre del socio o inversor.")
	}
	if in.Invertido <= 0 || !esEntero(in.Invertido) || !esEntero(in.Retorno) {
		return 0, invalido("El dinero invertido debe ser mayor a cero, en pesos sin decimales.")
	}
	if in.Retorno < in.Invertido {
		return 0, invalido("El total a devolver no puede ser menor que el dinero invertido.")
	}
	f, err := s.parseFecha(in.Fecha, "ingreso")
	if err != nil {
		return 0, err
	}
	if f.After(s.Hoy()) {
		return 0, invalido("La fecha de la inversión no puede ser futura.")
	}
	dia := f.Format("2006-01-02")
	var id int64
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		idCuenta, err := resolverCuenta(ctx, tx, in.IDCuenta, in.CuentaNueva)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `
			INSERT INTO Deudas_Fondeo (prestamista, monto_prestado, monto_total_pagar, saldo_pendiente, fecha_prestamo, id_usuario_registro, id_cuenta, motivo_ingreso)
			VALUES (?, ?, ?, ?, ?, ?, ?, 'Incremento inversión')`, in.Prestamista, in.Invertido, in.Retorno, in.Retorno, dia, a.IDUsuario, idCuenta)
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		if _, err := tx.ExecContext(ctx, `INSERT INTO Bolsas_Capital (nombre_bolsa, saldo_actual, inversion_inicial, fecha_creacion) VALUES (?, ?, ?, ?)`, in.Prestamista, in.Invertido, in.Invertido, dia); err != nil {
			return err
		}
		return s.auditar(ctx, tx, a, "FONDEO REGISTRADO", fmt.Sprintf("Recibió %s de %s (fecha %s)", FmtCOP(in.Invertido), in.Prestamista, dia))
	})
	return id, err
}

// PagoSocioEntrada son los datos de un pago a un socio.
type PagoSocioEntrada struct {
	IDDeuda     int64   `json:"id_deuda"`
	Capital     float64 `json:"capital"`
	Rendimiento float64 `json:"rendimiento"`
	Fecha       string  `json:"fecha"`
}

// PagarSocio registra la devolución de capital y el rendimiento pagado a un
// socio. No deja pagar más de lo que se le debe.
func (s *Servicio) PagarSocio(ctx context.Context, a Actor, in *PagoSocioEntrada) error {
	if in.Capital < 0 || in.Rendimiento < 0 || !esEntero(in.Capital) || !esEntero(in.Rendimiento) {
		return invalido("Los valores deben ir en pesos, sin decimales ni negativos.")
	}
	total := in.Capital + in.Rendimiento
	if total <= 0 {
		return invalido("El pago total debe ser mayor a cero.")
	}
	f, err := s.parseFecha(in.Fecha, "pago")
	if err != nil {
		return err
	}
	if f.After(s.Hoy()) {
		return invalido("La fecha del pago no puede ser futura.")
	}
	dia := f.Format("2006-01-02")
	return s.DB.Tx(ctx, func(tx *sql.Tx) error {
		d, err := db.Una(ctx, tx, `SELECT id_deuda, prestamista, saldo_pendiente FROM Deudas_Fondeo WHERE id_deuda = ? FOR UPDATE`, in.IDDeuda)
		if err != nil {
			return err
		}
		if d == nil {
			return noExiste("La deuda con el socio no existe.")
		}
		if total > d.F("saldo_pendiente") {
			return invalido("El pago supera lo que se le debe a %s. Deuda actual: %s.", d.S("prestamista"), FmtCOP(d.F("saldo_pendiente")))
		}
		if _, err := tx.ExecContext(ctx, `UPDATE Deudas_Fondeo SET saldo_pendiente = saldo_pendiente - ? WHERE id_deuda = ?`, total, in.IDDeuda); err != nil {
			return err
		}
		if in.Capital > 0 {
			if _, err := tx.ExecContext(ctx, `INSERT INTO Pagos_Deuda (id_deuda, monto_pagado, fecha_pago, id_usuario_registro) VALUES (?, ?, ?, ?)`, in.IDDeuda, in.Capital, dia, a.IDUsuario); err != nil {
				return err
			}
		}
		if in.Rendimiento > 0 {
			desc := fmt.Sprintf("Costo de Fondeo (Rendimiento pagado a %s)", d.S("prestamista"))
			if _, err := tx.ExecContext(ctx, `INSERT INTO Gastos_Operativos (descripcion, monto, fecha_gasto, estado_pago, id_usuario_registro, tipo_gasto) VALUES (?, ?, ?, 'Pagado', ?, ?)`, desc, in.Rendimiento, dia, a.IDUsuario, TipoGastoSocios); err != nil {
				return err
			}
		}
		if err := moverCajaGeneral(ctx, tx, -total); err != nil {
			return err
		}
		return s.auditar(ctx, tx, a, "PAGO A SOCIO", fmt.Sprintf("Entregó %s a %s (Cap: %s / Int: %s)", FmtCOP(total), d.S("prestamista"), FmtCOP(in.Capital), FmtCOP(in.Rendimiento)))
	})
}

// ---------------------------------------------------------------------------
// Fondo externo: control de lo que falta por entregar (decisión 11).
// ---------------------------------------------------------------------------

// Fondo resume el dinero de las cuotas de créditos vendidos al fondo externo.
// Esas cuotas las recibe DaTo pero no son suyas ni suman a la caja oficial.
type Fondo struct {
	Recibido  float64
	Entregado float64
	Pendiente float64
	Creditos  []db.Fila
	Entregas  []db.Fila
}

// ResumenFondo calcula solo los totales (lo usa el Panel).
func (s *Servicio) ResumenFondo(ctx context.Context) (*Fondo, error) {
	f, err := db.Una(ctx, s.DB.SQL, `
		SELECT
			(SELECT IFNULL(SUM(p.monto_recibido), 0) FROM Pagos p JOIN Creditos c ON p.id_credito = c.id_credito
				WHERE p.anulado = 0 AND c.anulado = 0 AND c.propietario_cartera = 'Fondo Externo' AND p.motivo_ingreso = 'Pago Cuotas') AS recibido,
			(SELECT IFNULL(SUM(monto), 0) FROM Entregas_Fondo WHERE anulado = 0) AS entregado`)
	if err != nil {
		return nil, err
	}
	r := &Fondo{Recibido: f.F("recibido"), Entregado: f.F("entregado")}
	r.Pendiente = r.Recibido - r.Entregado
	return r, nil
}

// FondoExterno devuelve los totales con el detalle por crédito y las entregas.
func (s *Servicio) FondoExterno(ctx context.Context) (*Fondo, error) {
	r, err := s.ResumenFondo(ctx)
	if err != nil {
		return nil, err
	}
	if r.Creditos, err = db.Todas(ctx, s.DB.SQL, `
		SELECT c.id_credito, cl.nombre_completo, c.estado, c.valor_cuota, c.fecha_inicio,
			IFNULL((SELECT SUM(p.monto_recibido) FROM Pagos p WHERE p.id_credito = c.id_credito AND p.anulado = 0 AND p.motivo_ingreso = 'Pago Cuotas'), 0) AS recibido,
			(SELECT MAX(p.fecha_pago) FROM Pagos p WHERE p.id_credito = c.id_credito AND p.anulado = 0 AND p.motivo_ingreso = 'Pago Cuotas') AS ultimo_pago
		FROM Creditos c JOIN Clientes cl ON c.id_cliente = cl.id_cliente
		WHERE c.anulado = 0 AND c.propietario_cartera = 'Fondo Externo'
		ORDER BY c.id_credito DESC`); err != nil {
		return nil, err
	}
	if r.Entregas, err = db.Todas(ctx, s.DB.SQL, `
		SELECT e.id_entrega, e.monto, e.fecha_entrega, e.nota, u.nombre_completo AS usuario
		FROM Entregas_Fondo e LEFT JOIN Usuarios u ON e.id_usuario_registro = u.id_usuario
		WHERE e.anulado = 0 ORDER BY e.fecha_entrega DESC, e.id_entrega DESC`); err != nil {
		return nil, err
	}
	return r, nil
}

// RegistrarEntregaFondo anota dinero entregado al fondo. No mueve la caja
// oficial, porque las cuotas del fondo nunca entraron a ella.
func (s *Servicio) RegistrarEntregaFondo(ctx context.Context, a Actor, monto float64, fecha, nota string) (int64, error) {
	if monto <= 0 || !esEntero(monto) {
		return 0, invalido("El valor entregado debe ser mayor a cero, en pesos sin decimales.")
	}
	f, err := s.parseFecha(fecha, "entrega")
	if err != nil {
		return 0, err
	}
	if f.After(s.Hoy()) {
		return 0, invalido("La fecha de la entrega no puede ser futura.")
	}
	var id int64
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO Entregas_Fondo (monto, fecha_entrega, nota, id_usuario_registro, creado_en) VALUES (?, ?, ?, ?, NOW())`, monto, f.Format("2006-01-02"), limpiar(nota, 255), a.IDUsuario)
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		return s.auditar(ctx, tx, a, "ENTREGA AL FONDO", fmt.Sprintf("Registró entrega de %s al fondo externo (fecha %s)", FmtCOP(monto), f.Format("2006-01-02")))
	})
	return id, err
}

// AnularEntregaFondo marca una entrega como anulada.
func (s *Servicio) AnularEntregaFondo(ctx context.Context, a Actor, id int64) error {
	return s.DB.Tx(ctx, func(tx *sql.Tx) error {
		e, err := db.Una(ctx, tx, `SELECT monto, anulado FROM Entregas_Fondo WHERE id_entrega = ? FOR UPDATE`, id)
		if err != nil {
			return err
		}
		if e == nil {
			return noExiste("La entrega no existe.")
		}
		if e.B("anulado") {
			return conflicto("Esta entrega ya estaba anulada.")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE Entregas_Fondo SET anulado = 1, anulado_por = ?, anulado_en = NOW() WHERE id_entrega = ?`, a.IDUsuario, id); err != nil {
			return err
		}
		return s.auditar(ctx, tx, a, "ENTREGA AL FONDO ANULADA", fmt.Sprintf("Anuló la entrega %d por %s", id, FmtCOP(e.F("monto"))))
	})
}

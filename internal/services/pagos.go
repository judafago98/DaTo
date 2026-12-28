package services

import (
	"context"
	"database/sql"
	"fmt"
	"math"

	"github.com/judafago98/dato/internal/db"
)

// Comportamientos de un pago de cuota (decisión 3).
const (
	PagoNormal       = "cuota"
	PagoReduceCuota  = "abono_reduce_cuota"
	PagoReduceTiempo = "abono_reduce_tiempo"
)

// PagoEntrada son los datos del formulario de caja.
type PagoEntrada struct {
	IDCredito   int64   `json:"id_credito"`
	Monto       float64 `json:"monto"`
	Fecha       string  `json:"fecha"`
	Tipo        string  `json:"tipo"`
	IDCuenta    int64   `json:"id_cuenta"`
	CuentaNueva string  `json:"cuenta_nueva"`
}

// PagoResultado describe cómo quedó el crédito después del pago.
type PagoResultado struct {
	IDPago          int64   `json:"id_pago"`
	Interes         float64 `json:"interes"`
	Capital         float64 `json:"capital"`
	SaldoNuevo      float64 `json:"saldo_nuevo"`
	CreditoPagado   bool    `json:"credito_pagado"`
	CuotaAnterior   float64 `json:"cuota_anterior"`
	CuotaNueva      float64 `json:"cuota_nueva"`
	CuotasRestantes int     `json:"cuotas_restantes"`
	Mensaje         string  `json:"mensaje"`
}

// saldoDeCredito calcula la deuda de capital dentro de una transacción, con
// el crédito ya bloqueado.
func saldoDeCredito(ctx context.Context, tx *sql.Tx, idCredito int64, financiado float64) (float64, error) {
	f, err := db.Una(ctx, tx, `SELECT IFNULL(SUM(capital_abonado), 0) AS cap FROM Pagos WHERE id_credito = ? AND anulado = 0 AND motivo_ingreso NOT IN `+sqlNoAbonanCapital, idCredito)
	if err != nil {
		return 0, err
	}
	return financiado - f.F("cap"), nil
}

// RegistrarPago recibe un pago de cuota. Bloquea el crédito mientras calcula,
// de modo que dos pagos simultáneos no usan el mismo saldo.
func (s *Servicio) RegistrarPago(ctx context.Context, a Actor, in *PagoEntrada) (*PagoResultado, error) {
	if in.Monto <= 0 {
		return nil, invalido("El monto debe ser mayor a cero.")
	}
	if !esEntero(in.Monto) {
		return nil, invalido("El monto debe ir en pesos, sin decimales.")
	}
	fecha, err := s.parseFecha(in.Fecha, "pago")
	if err != nil {
		return nil, invalido("Selecciona la fecha en que el cliente entregó el dinero.")
	}
	if fecha.After(s.Hoy()) {
		return nil, invalido("La fecha del pago no puede ser futura.")
	}
	var tipoTexto string
	switch in.Tipo {
	case PagoNormal, "":
		in.Tipo, tipoTexto = PagoNormal, TipoPagoCuota
	case PagoReduceCuota:
		tipoTexto = TipoPagoReduceCuota
	case PagoReduceTiempo:
		tipoTexto = TipoPagoReduceTiempo
	default:
		return nil, invalido("El tipo de pago no es válido.")
	}

	res := &PagoResultado{}
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		c, err := db.Una(ctx, tx, `
			SELECT id_credito, estado, anulado, monto_financiado, tasa_interes_mensual, valor_cuota, plazo_meses, propietario_cartera
			FROM Creditos WHERE id_credito = ? FOR UPDATE`, in.IDCredito)
		if err != nil {
			return err
		}
		if c == nil || c.B("anulado") {
			return noExiste("El crédito #%d no existe.", in.IDCredito)
		}
		if c.S("estado") != EstadoActivo {
			return conflicto("El crédito #%d ya no está activo.", in.IDCredito)
		}
		tasa, cuota, plazo := c.F("tasa_interes_mensual"), c.F("valor_cuota"), int(c.I("plazo_meses"))
		saldo, err := saldoDeCredito(ctx, tx, in.IDCredito, c.F("monto_financiado"))
		if err != nil {
			return err
		}

		// Decisión 12: no se recibe más de lo que hace falta para quedar a paz y salvo.
		// Se permite redondear hacia arriba al peso, porque el paz y salvo puede tener centavos.
		maximo := math.Ceil(PazYSalvo(saldo, tasa))
		if in.Monto > maximo {
			return invalido("El pago supera lo que debe el cliente. Para quedar a paz y salvo hoy necesita exactamente %s.", FmtCOP(maximo))
		}

		idCuenta, err := resolverCuenta(ctx, tx, in.IDCuenta, in.CuentaNueva)
		if err != nil {
			return err
		}

		im := ImputarPago(saldo, tasa, in.Monto)
		res.Interes, res.Capital, res.SaldoNuevo = im.InteresCobrado, im.Capital, im.SaldoNuevo
		res.CuotaAnterior, res.CuotaNueva = cuota, cuota

		// Abono para reducir la cuota: se calcula antes de insertar para guardar la cuota anterior.
		var cuotaPrevia any
		if im.SaldoNuevo >= 1 && in.Tipo == PagoReduceCuota {
			nueva, meses := ReducirCuota(saldo, im.SaldoNuevo, tasa, cuota, in.Monto, plazo)
			res.CuotaNueva, res.CuotasRestantes = float64(nueva), meses
			cuotaPrevia = cuota
		}

		ins, err := tx.ExecContext(ctx, `
			INSERT INTO Pagos (id_credito, monto_recibido, tipo_pago, capital_abonado, interes_cobrado, fecha_pago, id_usuario_registro, id_cuenta, motivo_ingreso, valor_cuota_previa)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			in.IDCredito, in.Monto, tipoTexto, im.Capital, im.InteresCobrado, fecha.Format("2006-01-02")+" 00:00:00", a.IDUsuario, idCuenta, MotivoCuotas, cuotaPrevia)
		if err != nil {
			return err
		}
		if res.IDPago, err = ins.LastInsertId(); err != nil {
			return err
		}

		// Las cuotas de créditos vendidos a un fondo no son dinero de DaTo: no suman a la caja.
		if err := moverCajaGeneral(ctx, tx, aporteACaja(MotivoCuotas, c.S("propietario_cartera"), in.Monto)); err != nil {
			return err
		}

		switch {
		case im.SaldoNuevo < 1:
			// Cierra el crédito si la deuda queda por debajo de 1 peso.
			res.CreditoPagado = true
			res.Mensaje = "Pago registrado. El crédito quedó a paz y salvo."
			if _, err := tx.ExecContext(ctx, `UPDATE Creditos SET estado = 'Pagado' WHERE id_credito = ?`, in.IDCredito); err != nil {
				return err
			}
		case in.Tipo == PagoReduceCuota:
			if _, err := tx.ExecContext(ctx, `UPDATE Creditos SET valor_cuota = ? WHERE id_credito = ?`, res.CuotaNueva, in.IDCredito); err != nil {
				return err
			}
			res.Mensaje = fmt.Sprintf("Pago registrado. La cuota bajó de %s a %s y quedan %d cuotas.", FmtCOP(cuota), FmtCOP(res.CuotaNueva), res.CuotasRestantes)
		case in.Tipo == PagoReduceTiempo:
			res.CuotasRestantes = MesesRestantes(im.SaldoNuevo, tasa, cuota)
			res.Mensaje = fmt.Sprintf("Pago registrado. La cuota sigue en %s y ahora quedan %d cuotas.", FmtCOP(cuota), res.CuotasRestantes)
		default:
			res.CuotasRestantes = MesesRestantes(im.SaldoNuevo, tasa, cuota)
			res.Mensaje = "Pago registrado."
		}

		return s.auditar(ctx, tx, a, "PAGO REGISTRADO", fmt.Sprintf("Recibió %s para el crédito %d (pago %d)", FmtCOP(in.Monto), in.IDCredito, res.IDPago))
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// AnularPago marca un pago de cuota como anulado (decisión 8) y deshace
// exactamente lo que ese pago hizo: saca de la caja lo que había sumado,
// devuelve la cuota anterior si el pago la había cambiado y recalcula el
// estado del crédito según su saldo real.
func (s *Servicio) AnularPago(ctx context.Context, a Actor, idPago int64, motivo string) error {
	motivo = limpiar(motivo, 255)
	if len([]rune(motivo)) < 5 {
		return invalido("Escribe el motivo de la anulación (mínimo 5 letras).")
	}
	return s.DB.Tx(ctx, func(tx *sql.Tx) error {
		ref, err := db.Una(ctx, tx, `SELECT id_credito FROM Pagos WHERE id_pago = ?`, idPago)
		if err != nil {
			return err
		}
		if ref == nil {
			return noExiste("El pago #%d no existe.", idPago)
		}
		idCredito := ref.I("id_credito")
		// Primero el crédito y luego el pago, siempre en ese orden, para no cruzar bloqueos.
		c, err := db.Una(ctx, tx, `SELECT id_credito, anulado, monto_financiado, propietario_cartera, valor_cuota FROM Creditos WHERE id_credito = ? FOR UPDATE`, idCredito)
		if err != nil {
			return err
		}
		if c == nil || c.B("anulado") {
			return conflicto("La venta de este pago está anulada.")
		}
		p, err := db.Una(ctx, tx, `SELECT id_pago, monto_recibido, motivo_ingreso, anulado, valor_cuota_previa FROM Pagos WHERE id_pago = ? FOR UPDATE`, idPago)
		if err != nil {
			return err
		}
		if p.B("anulado") {
			return conflicto("El pago #%d ya estaba anulado.", idPago)
		}
		if p.S("motivo_ingreso") != MotivoCuotas {
			return conflicto("Este movimiento hace parte de la venta (abono inicial, contado, retoma o venta de cartera). Para deshacerlo hay que anular la venta completa.")
		}
		// Si un pago posterior cambió la cuota, anular este dejaría la cuota en un valor que no corresponde.
		posterior, err := db.Una(ctx, tx, `SELECT COUNT(*) AS n FROM Pagos WHERE id_credito = ? AND anulado = 0 AND id_pago > ? AND valor_cuota_previa IS NOT NULL`, idCredito, idPago)
		if err != nil {
			return err
		}
		if posterior.I("n") > 0 {
			return conflicto("Después de este pago hay un abono que cambió la cuota. Anula primero ese abono.")
		}

		monto := p.F("monto_recibido")
		salida := aporteACaja(MotivoCuotas, c.S("propietario_cartera"), monto)
		if err := moverCajaGeneral(ctx, tx, -salida); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE Pagos SET anulado = 1, anulado_por = ?, anulado_en = NOW(), motivo_anulacion = ? WHERE id_pago = ?`, a.IDUsuario, motivo, idPago); err != nil {
			return err
		}
		if !p.Nulo("valor_cuota_previa") {
			if _, err := tx.ExecContext(ctx, `UPDATE Creditos SET valor_cuota = ? WHERE id_credito = ?`, p.F("valor_cuota_previa"), idCredito); err != nil {
				return err
			}
		}
		saldo, err := saldoDeCredito(ctx, tx, idCredito, c.F("monto_financiado"))
		if err != nil {
			return err
		}
		estado := EstadoPagado
		if saldo >= 1 {
			estado = EstadoActivo
		}
		if _, err := tx.ExecContext(ctx, `UPDATE Creditos SET estado = ? WHERE id_credito = ?`, estado, idCredito); err != nil {
			return err
		}
		return s.auditar(ctx, tx, a, "PAGO ANULADO", fmt.Sprintf("Anuló el pago %d por %s del crédito %d. Salió de caja %s. Motivo: %s", idPago, FmtCOP(monto), idCredito, FmtCOP(salida), motivo))
	})
}

// PagosRecientes lista los últimos pagos de cuota vigentes, para anular.
func (s *Servicio) PagosRecientes(ctx context.Context, limite int) ([]db.Fila, error) {
	return db.Todas(ctx, s.DB.SQL, `
		SELECT p.id_pago, p.id_credito, cl.nombre_completo, p.monto_recibido, p.fecha_pago, p.tipo_pago
		FROM Pagos p JOIN Creditos c ON p.id_credito = c.id_credito JOIN Clientes cl ON c.id_cliente = cl.id_cliente
		WHERE p.anulado = 0 AND c.anulado = 0 AND p.motivo_ingreso = 'Pago Cuotas'
		ORDER BY p.id_pago DESC LIMIT ?`, limite)
}

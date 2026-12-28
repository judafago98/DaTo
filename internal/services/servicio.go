package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/judafago98/dato/internal/config"
	"github.com/judafago98/dato/internal/db"
)

// Servicio da acceso a las reglas de negocio que necesitan la base de datos.
type Servicio struct {
	DB  *db.DB
	Cfg *config.Config
	// Ahora permite fijar el reloj en las pruebas.
	Ahora func() time.Time
}

// Nuevo crea el servicio.
func Nuevo(d *db.DB, c *config.Config) *Servicio {
	return &Servicio{DB: d, Cfg: c, Ahora: time.Now}
}

// Hoy es la fecha actual en Bogotá, a medianoche.
func (s *Servicio) Hoy() time.Time {
	a := s.Ahora().In(s.Cfg.TZ)
	return time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, s.Cfg.TZ)
}

// Actor es quien ejecuta una operación, para el registro de auditoría.
type Actor struct {
	IDUsuario int64
	IP        string
}

// ErrNegocio es un error que se le puede mostrar al usuario tal cual, con el
// código HTTP que le corresponde.
type ErrNegocio struct {
	Estado int
	Msg    string
}

func (e *ErrNegocio) Error() string { return e.Msg }

func invalido(formato string, a ...any) error {
	return &ErrNegocio{Estado: http.StatusBadRequest, Msg: fmt.Sprintf(formato, a...)}
}

func conflicto(formato string, a ...any) error {
	return &ErrNegocio{Estado: http.StatusConflict, Msg: fmt.Sprintf(formato, a...)}
}

func noExiste(formato string, a ...any) error {
	return &ErrNegocio{Estado: http.StatusNotFound, Msg: fmt.Sprintf(formato, a...)}
}

// ComoNegocio extrae el ErrNegocio de un error, si lo es.
func ComoNegocio(err error) (*ErrNegocio, bool) {
	var e *ErrNegocio
	if errors.As(err, &e) {
		return e, true
	}
	return nil, false
}

// Valores de Pagos.motivo_ingreso (catálogo de la sección 5.16).
const (
	MotivoCuotas       = "Pago Cuotas"
	MotivoAbonoInicial = "Abono Inicial (Factura)"
	MotivoContado      = "Pago Contado"
	MotivoRetoma       = "Cruce Retoma Bodega"
	MotivoVentaCartera = "Venta de Cartera a Externo"
	MotivoRetomaLegado = "Ingreso Retoma Bodega" // solo en datos antiguos
)

// Valores de Pagos.tipo_pago para los pagos de cuotas.
const (
	TipoPagoCuota        = "Pago de Cuota Mensual"
	TipoPagoReduceCuota  = "Abono Extra (Reduce el valor de la cuota)"
	TipoPagoReduceTiempo = "Abono Extra (Reduce el tiempo del crédito)"
	PropietarioDaTo      = "DaTo"
	PropietarioFondo     = "Fondo Externo"
	TipoGastoComision    = "Gasto Operativo" // así se guardan las comisiones de venta
	TipoGastoOperativo   = "Gasto Operativo (Luz, Arriendo, Papelería)"
	TipoGastoProveedor   = "Pago a Proveedor de Mercancía" // retirado de las salidas nuevas (decisión 10)
	TipoGastoCadena      = "Aporte a Cadena / Fondo Fijo"
	TipoGastoSocios      = "Costo Financiero (Pago a Socios)"
	EstadoActivo         = "Activo"
	EstadoPagado         = "Pagado"
	EstadoAnulado        = "Anulado"
	InventarioDisponible = "Disponible"
	InventarioVendido    = "Vendido"
)

// Filtros de motivo usados en las consultas originales.
const (
	// Movimientos que no cuentan como pago de cuota (plan de pagos, último pago).
	sqlNoSonCuotas = `('Cruce Retoma Bodega', 'Abono Inicial (Factura)', 'Ingreso Retoma Bodega', 'Pago Contado', 'Venta de Cartera a Externo')`
	// Movimientos que no abonan capital (saldo y paz y salvo).
	sqlNoAbonanCapital = `('Cruce Retoma Bodega', 'Abono Inicial (Factura)', 'Ingreso Retoma Bodega', 'Venta de Cartera a Externo')`
)

// moverCajaGeneral suma (o resta, con valor negativo) dinero a la caja
// general, que es el primer bolsillo (decisión 4). Es la misma sentencia de la
// aplicación anterior.
func moverCajaGeneral(ctx context.Context, tx *sql.Tx, delta float64) error {
	if delta == 0 {
		return nil
	}
	res, err := tx.ExecContext(ctx, `UPDATE Bolsas_Capital SET saldo_actual = saldo_actual + ? ORDER BY id_bolsa ASC LIMIT 1`, delta)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return conflicto("No existe ningún bolsillo de capital. Crea primero la caja general.")
	}
	return nil
}

// auditar deja el rastro en Log_Auditoria dentro de la misma transacción: si
// la operación se revierte, el registro también.
func (s *Servicio) auditar(ctx context.Context, q db.Q, a Actor, accion, detalle string) error {
	var id any
	if a.IDUsuario > 0 {
		id = a.IDUsuario
	}
	_, err := q.ExecContext(ctx, `INSERT INTO Log_Auditoria (id_usuario, accion, detalle, ip_address, fecha_hora) VALUES (?, ?, ?, ?, NOW())`, id, accion, detalle, a.IP)
	return err
}

// Auditar registra un evento fuera de una transacción (por ejemplo un ingreso).
func (s *Servicio) Auditar(ctx context.Context, a Actor, accion, detalle string) error {
	return s.auditar(ctx, s.DB.SQL, a, accion, detalle)
}

// parseFecha lee una fecha AAAA-MM-DD en la zona de Bogotá.
func (s *Servicio) parseFecha(texto, campo string) (time.Time, error) {
	t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(texto), s.Cfg.TZ)
	if err != nil {
		return time.Time{}, invalido("La fecha de %s no es válida.", campo)
	}
	if t.Year() < 2000 || t.Year() > 2100 {
		return time.Time{}, invalido("La fecha de %s está fuera de rango.", campo)
	}
	return t, nil
}

// esEntero indica si un valor en pesos no tiene decimales.
func esEntero(v float64) bool { return v == float64(int64(v)) }

// limpiar recorta espacios y limita el largo de un texto escrito por el usuario.
func limpiar(texto string, max int) string {
	texto = strings.TrimSpace(texto)
	if r := []rune(texto); len(r) > max {
		texto = string(r[:max])
	}
	return texto
}

// resolverCuenta devuelve el id de la cuenta bancaria elegida, creándola si
// el usuario escribió una nueva.
func resolverCuenta(ctx context.Context, tx *sql.Tx, idCuenta int64, nueva string) (int64, error) {
	nueva = limpiar(nueva, 120)
	if nueva != "" {
		f, err := db.Una(ctx, tx, `SELECT id_cuenta FROM Cuentas_Bancarias WHERE nombre_cuenta = ? LIMIT 1`, nueva)
		if err != nil {
			return 0, err
		}
		if f != nil {
			return f.I("id_cuenta"), nil
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO Cuentas_Bancarias (nombre_cuenta) VALUES (?)`, nueva)
		if err != nil {
			return 0, err
		}
		return res.LastInsertId()
	}
	if idCuenta <= 0 {
		return 0, invalido("Selecciona la cuenta a la que entró el dinero.")
	}
	f, err := db.Una(ctx, tx, `SELECT id_cuenta FROM Cuentas_Bancarias WHERE id_cuenta = ?`, idCuenta)
	if err != nil {
		return 0, err
	}
	if f == nil {
		return 0, invalido("La cuenta bancaria seleccionada no existe.")
	}
	return idCuenta, nil
}

// Opcion es un elemento de una lista desplegable.
type Opcion struct {
	ID    int64
	Texto string
}

// Cuentas lista las cuentas bancarias en orden alfabético.
func (s *Servicio) Cuentas(ctx context.Context) ([]Opcion, error) {
	filas, err := db.Todas(ctx, s.DB.SQL, `SELECT id_cuenta, nombre_cuenta FROM Cuentas_Bancarias ORDER BY nombre_cuenta ASC`)
	if err != nil {
		return nil, err
	}
	out := make([]Opcion, 0, len(filas))
	for _, f := range filas {
		out = append(out, Opcion{ID: f.I("id_cuenta"), Texto: f.S("nombre_cuenta")})
	}
	return out, nil
}

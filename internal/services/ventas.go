package services

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/judafago98/dato/internal/db"
)

// Modalidades de venta.
const (
	VentaFinanciado = "financiado"
	VentaSepare     = "separe"
	VentaContado    = "contado"
	VentaFondeo     = "fondeo_externo"
)

// CuotaEntrada es una cuota pactada a mano en un Plan Separé.
type CuotaEntrada struct {
	Valor float64 `json:"valor"`
	Fecha string  `json:"fecha"`
}

// VentaEntrada son los datos que llegan del formulario de ventas.
type VentaEntrada struct {
	Tipo              string         `json:"tipo"`
	IDCliente         int64          `json:"id_cliente"`
	IMEIs             []string       `json:"imeis"`
	IMEIRetoma        string         `json:"imei_retoma"`
	FechaVenta        string         `json:"fecha_venta"`
	FechaPrimeraCuota string         `json:"fecha_primera_cuota"`
	Precio            float64        `json:"precio"`
	AbonoEfectivo     float64        `json:"abono_efectivo"`
	Plazo             int            `json:"plazo"`
	Tasa              float64        `json:"tasa"` // porcentaje mensual
	Comision          float64        `json:"comision"`
	Vendedor          string         `json:"vendedor"`
	VendedorNuevo     string         `json:"vendedor_nuevo"`
	IDCuenta          int64          `json:"id_cuenta"`
	CuentaNueva       string         `json:"cuenta_nueva"`
	Cuotas            []CuotaEntrada `json:"cuotas"`
}

// Cotizacion es el resultado de calcular una venta antes de guardarla.
type Cotizacion struct {
	ValorRetoma     float64           `json:"valor_retoma"`
	AbonoTotal      float64           `json:"abono_total"`
	Financiado      float64           `json:"financiado"`
	Cuota           int64             `json:"cuota"`
	TotalAPagar     float64           `json:"total_a_pagar"`
	InteresTotal    float64           `json:"interes_total"`
	ValorFinal      float64           `json:"valor_final"`
	DineroACajaHoy  float64           `json:"dinero_a_caja_hoy"`
	Estado          string            `json:"estado"`
	CuotasSugeridas []CuotaEntrada    `json:"cuotas_sugeridas,omitempty"`
	Textos          map[string]string `json:"textos"`
}

// calcularVenta aplica las reglas de app.py:1311-1392 y 1431-1436 a los datos
// del formulario, una vez conocido el valor de la retoma.
func (s *Servicio) calcularVenta(in *VentaEntrada, valRetoma float64) (*Cotizacion, error) {
	c := &Cotizacion{ValorRetoma: valRetoma}
	switch in.Tipo {
	case VentaFinanciado, VentaFondeo:
		c.AbonoTotal = in.AbonoEfectivo + valRetoma
		c.Financiado = in.Precio - c.AbonoTotal
		if c.Financiado > 0 && in.Plazo > 0 {
			c.Cuota = CuotaFija(c.Financiado, in.Tasa, in.Plazo)
			c.TotalAPagar = float64(c.Cuota) * float64(in.Plazo)
			c.InteresTotal = c.TotalAPagar - c.Financiado
			c.ValorFinal = c.TotalAPagar + c.AbonoTotal
		}
		if in.Tipo == VentaFondeo {
			c.DineroACajaHoy = in.Precio - valRetoma
		} else {
			c.DineroACajaHoy = in.AbonoEfectivo
		}
	case VentaSepare:
		c.AbonoTotal = in.AbonoEfectivo + valRetoma
		c.Financiado = in.Precio - c.AbonoTotal
		c.DineroACajaHoy = in.AbonoEfectivo
		if len(in.Cuotas) > 0 {
			c.Cuota = int64(in.Cuotas[0].Valor)
		}
	case VentaContado:
		c.AbonoTotal = in.Precio
		c.Financiado = 0
		c.DineroACajaHoy = in.Precio - valRetoma
	default:
		return nil, invalido("Selecciona la modalidad de la venta.")
	}
	c.Estado = EstadoPagado
	if in.Tipo != VentaContado && c.Financiado >= 1 {
		c.Estado = EstadoActivo
	}
	c.Textos = map[string]string{
		"valor_retoma":      FmtCOP(c.ValorRetoma),
		"abono_total":       FmtCOP(c.AbonoTotal),
		"financiado":        FmtCOP(c.Financiado),
		"cuota":             FmtCOP(float64(c.Cuota)),
		"interes_total":     FmtCOP(c.InteresTotal),
		"valor_final":       FmtCOP(c.ValorFinal),
		"dinero_a_caja_hoy": FmtCOP(c.DineroACajaHoy),
	}
	return c, nil
}

// CotizarVenta calcula cuota, intereses y dinero que entra hoy, sin guardar
// nada. Para el Plan Separé propone las cuotas iguales, una por mes.
func (s *Servicio) CotizarVenta(ctx context.Context, in *VentaEntrada) (*Cotizacion, error) {
	valRetoma := 0.0
	if imei := strings.TrimSpace(in.IMEIRetoma); imei != "" {
		f, err := db.Una(ctx, s.DB.SQL, `SELECT costo_adquisicion FROM Inventario WHERE imei = ? AND eliminado = 0`, imei)
		if err != nil {
			return nil, err
		}
		if f == nil {
			return nil, invalido("El equipo de retoma no existe en bodega.")
		}
		valRetoma = f.F("costo_adquisicion")
	}
	c, err := s.calcularVenta(in, valRetoma)
	if err != nil {
		return nil, err
	}
	if in.Tipo == VentaSepare && in.Plazo > 0 && in.Plazo <= 72 {
		primera, err := s.parseFecha(in.FechaPrimeraCuota, "la primera cuota")
		if err == nil {
			base := float64(int64(c.Financiado / float64(in.Plazo)))
			for i := 0; i < in.Plazo; i++ {
				c.CuotasSugeridas = append(c.CuotasSugeridas, CuotaEntrada{Valor: base, Fecha: SumarMesesExactos(primera, i).Format("2006-01-02")})
			}
		}
	}
	return c, nil
}

// RegistrarVenta guarda una venta completa en una sola transacción: crédito,
// equipos, cuotas, pagos iniciales, caja y comisión. Si algo falla no queda
// nada escrito. Devuelve el número del crédito.
func (s *Servicio) RegistrarVenta(ctx context.Context, a Actor, in *VentaEntrada) (int64, error) {
	// --- Validaciones que no necesitan la base ---
	if in.Tipo != VentaFinanciado && in.Tipo != VentaSepare && in.Tipo != VentaContado && in.Tipo != VentaFondeo {
		return 0, invalido("Selecciona la modalidad de la venta.")
	}
	if in.IDCliente <= 0 {
		return 0, invalido("Selecciona el cliente.")
	}
	imeis := make([]string, 0, len(in.IMEIs))
	vistos := map[string]bool{}
	for _, i := range in.IMEIs {
		i = strings.TrimSpace(i)
		if i != "" && !vistos[i] {
			vistos[i] = true
			imeis = append(imeis, i)
		}
	}
	if len(imeis) == 0 {
		return 0, invalido("Debes seleccionar mínimo un equipo para vender.")
	}
	if in.Precio <= 0 {
		return 0, invalido("El valor de la factura debe ser mayor a cero.")
	}
	if !esEntero(in.Precio) || !esEntero(in.AbonoEfectivo) || !esEntero(in.Comision) {
		return 0, invalido("Los valores deben ir en pesos, sin decimales.")
	}
	if in.AbonoEfectivo < 0 || in.Comision < 0 {
		return 0, invalido("Los valores no pueden ser negativos.")
	}
	in.IMEIRetoma = strings.TrimSpace(in.IMEIRetoma)
	if in.IMEIRetoma != "" && vistos[in.IMEIRetoma] {
		return 0, invalido("El equipo de retoma no puede ser uno de los equipos que se venden.")
	}
	fechaVenta, err := s.parseFecha(in.FechaVenta, "venta")
	if err != nil {
		return 0, err
	}
	primeraCuota, err := s.parseFecha(in.FechaPrimeraCuota, "la primera cuota")
	if err != nil {
		return 0, err
	}
	switch in.Tipo {
	case VentaFinanciado, VentaFondeo:
		if in.Plazo < 1 || in.Plazo > 72 {
			return 0, invalido("El plazo debe estar entre 1 y 72 meses.")
		}
		if !s.Cfg.TasaPermitida(in.Tasa) {
			return 0, invalido("La tasa de interés no está entre las permitidas.")
		}
	case VentaSepare:
		in.Tasa = 0
		in.Plazo = len(in.Cuotas)
		if in.Plazo < 1 || in.Plazo > 72 {
			return 0, invalido("El Plan Separé debe tener entre 1 y 72 cuotas.")
		}
	case VentaContado:
		in.Tasa, in.Plazo, in.AbonoEfectivo = 0, 0, 0
	}
	vendedor := limpiar(in.VendedorNuevo, 120)
	vendedorNuevo := vendedor != ""
	if vendedor == "" {
		vendedor = limpiar(in.Vendedor, 120)
	}
	if in.Comision > 0 && vendedor == "" {
		return 0, invalido("Asigna un vendedor para pagarle su comisión.")
	}

	var idCredito int64
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		cli, err := db.Una(ctx, tx, `SELECT id_cliente, nombre_completo FROM Clientes WHERE id_cliente = ?`, in.IDCliente)
		if err != nil {
			return err
		}
		if cli == nil {
			return invalido("El cliente seleccionado no existe.")
		}

		// Se bloquean los equipos: dos vendedores no pueden vender el mismo a la vez.
		args := make([]any, len(imeis))
		for i, v := range imeis {
			args[i] = v
		}
		equipos, err := db.Todas(ctx, tx, `SELECT imei, estado, eliminado FROM Inventario WHERE imei IN (`+db.Lugares(len(args))+`) FOR UPDATE`, args...)
		if err != nil {
			return err
		}
		estado := map[string]db.Fila{}
		for _, e := range equipos {
			estado[e.S("imei")] = e
		}
		for _, i := range imeis {
			e, ok := estado[i]
			if !ok || e.B("eliminado") {
				return conflicto("El equipo %s ya no existe en bodega.", i)
			}
			if e.S("estado") != InventarioDisponible {
				return conflicto("El equipo %s ya no está disponible: fue vendido en otra operación.", i)
			}
		}

		// Retoma: debe estar en bodega como retoma y no haberse usado en otra venta (decisión 9).
		valRetoma := 0.0
		if in.IMEIRetoma != "" {
			r, err := db.Una(ctx, tx, `SELECT imei, estado, eliminado, tipo_ingreso, costo_adquisicion FROM Inventario WHERE imei = ? FOR UPDATE`, in.IMEIRetoma)
			if err != nil {
				return err
			}
			if r == nil || r.B("eliminado") || r.S("estado") != InventarioDisponible || r.S("tipo_ingreso") != "Retoma" {
				return conflicto("El equipo de retoma no está disponible en bodega como retoma.")
			}
			usado, err := db.Una(ctx, tx, `SELECT id_credito FROM Creditos WHERE imei_retoma = ? AND anulado = 0 LIMIT 1`, in.IMEIRetoma)
			if err != nil {
				return err
			}
			if usado != nil {
				return conflicto("Esa retoma ya se usó como parte de pago en la venta #%d.", usado.I("id_credito"))
			}
			valRetoma = r.F("costo_adquisicion")
		}

		cot, err := s.calcularVenta(in, valRetoma)
		if err != nil {
			return err
		}
		if in.Tipo != VentaContado && cot.AbonoTotal > in.Precio {
			return invalido("El abono (%s) no puede superar el valor de la factura (%s).", FmtCOP(cot.AbonoTotal), FmtCOP(in.Precio))
		}
		if in.Tipo == VentaContado && valRetoma > in.Precio {
			return invalido("El valor de la retoma (%s) no puede superar el valor de la venta (%s).", FmtCOP(valRetoma), FmtCOP(in.Precio))
		}

		// Plan Separé: las cuotas deben sumar exactamente la deuda.
		type cuotaProg struct {
			n     int
			valor float64
			fecha time.Time
		}
		var cuotas []cuotaProg
		if in.Tipo == VentaSepare {
			suma := 0.0
			for i, c := range in.Cuotas {
				if c.Valor < 0 || !esEntero(c.Valor) {
					return invalido("El valor de la cuota %d no es válido.", i+1)
				}
				f, err := s.parseFecha(c.Fecha, fmt.Sprintf("la cuota %d", i+1))
				if err != nil {
					return err
				}
				suma += c.Valor
				cuotas = append(cuotas, cuotaProg{n: i + 1, valor: c.Valor, fecha: f})
			}
			if suma != cot.Financiado {
				return invalido("Las cuotas suman %s y la deuda es %s. Deben ser iguales.", FmtCOP(suma), FmtCOP(cot.Financiado))
			}
		}

		// Cuenta bancaria: solo se exige cuando entra dinero hoy.
		var idCuenta any
		if cot.DineroACajaHoy > 0 {
			id, err := resolverCuenta(ctx, tx, in.IDCuenta, in.CuentaNueva)
			if err != nil {
				return err
			}
			idCuenta = id
		}

		if vendedorNuevo {
			if _, err := tx.ExecContext(ctx, `INSERT IGNORE INTO Vendedores (nombre) VALUES (?)`, vendedor); err != nil {
				return err
			}
		}

		propietario := PropietarioDaTo
		if in.Tipo == VentaFondeo {
			propietario = PropietarioFondo
		}
		estadoComision := "No Aplica"
		if in.Comision > 0 {
			estadoComision = "Pendiente"
		}
		var asesor, retoma any
		if vendedor != "" {
			asesor = vendedor
		}
		if in.IMEIRetoma != "" {
			retoma = in.IMEIRetoma
		}
		fVenta := fechaVenta.Format("2006-01-02")
		fPago := fVenta + " 00:00:00"

		res, err := tx.ExecContext(ctx, `
			INSERT INTO Creditos (id_cliente, imei, precio_venta, abono_inicial, monto_financiado, tasa_interes_mensual, plazo_meses,
			                      valor_cuota, valor_cuota_original, estado, fecha_inicio, fecha_primera_cuota, valor_comision,
			                      asesor_comision, estado_comision, id_usuario_registro, id_cuenta, propietario_cartera, imei_retoma)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			in.IDCliente, imeis[0], in.Precio, cot.AbonoTotal, cot.Financiado, in.Tasa/100.0, in.Plazo,
			cot.Cuota, cot.Cuota, cot.Estado, fVenta, primeraCuota.Format("2006-01-02"), in.Comision,
			asesor, estadoComision, a.IDUsuario, idCuenta, propietario, retoma)
		if err != nil {
			return err
		}
		if idCredito, err = res.LastInsertId(); err != nil {
			return err
		}

		for _, i := range imeis {
			if _, err := tx.ExecContext(ctx, `INSERT INTO Creditos_Items (id_credito, imei) VALUES (?, ?)`, idCredito, i); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE Inventario SET estado = 'Vendido' WHERE imei = ?`, i); err != nil {
				return err
			}
		}
		for _, c := range cuotas {
			if _, err := tx.ExecContext(ctx, `INSERT INTO Cuotas_Programadas (id_credito, numero_cuota, monto_esperado, fecha_vencimiento) VALUES (?, ?, ?, ?)`,
				idCredito, c.n, c.valor, c.fecha.Format("2006-01-02")); err != nil {
				return err
			}
		}

		// Dinero que entra hoy: cada movimiento queda en Pagos y suma a la caja general.
		ingreso := func(monto float64, tipo, motivo string) error {
			if monto <= 0 {
				return nil
			}
			if err := moverCajaGeneral(ctx, tx, monto); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `
				INSERT INTO Pagos (id_credito, monto_recibido, tipo_pago, capital_abonado, interes_cobrado, fecha_pago, id_usuario_registro, id_cuenta, motivo_ingreso)
				VALUES (?, ?, ?, 0, 0, ?, ?, ?, ?)`, idCredito, monto, tipo, fPago, a.IDUsuario, idCuenta, motivo)
			return err
		}
		switch in.Tipo {
		case VentaFondeo:
			if err := ingreso(in.AbonoEfectivo, "Abono Inicial", MotivoAbonoInicial); err != nil {
				return err
			}
			// El fondo paga hoy el resto de la factura.
			if err := ingreso(in.Precio-cot.AbonoTotal, "Venta a Fondo Externo", MotivoVentaCartera); err != nil {
				return err
			}
		case VentaContado:
			if err := ingreso(in.Precio-valRetoma, "Pago Contado", MotivoContado); err != nil {
				return err
			}
		default:
			if err := ingreso(in.AbonoEfectivo, "Abono Inicial", MotivoAbonoInicial); err != nil {
				return err
			}
		}
		// La retoma se cruza: su valor ya salió de un bolsillo al ingresarla a bodega y aquí vuelve a la caja.
		if err := ingreso(valRetoma, "Pago en Especie / Retoma", MotivoRetoma); err != nil {
			return err
		}

		if in.Comision > 0 && vendedor != "" {
			desc := fmt.Sprintf("Comisión Venta - %s (Cliente: %s)", vendedor, cli.S("nombre_completo"))
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO Gastos_Operativos (descripcion, monto, fecha_gasto, estado_pago, vendedor, id_credito, id_usuario_registro, tipo_gasto)
				VALUES (?, ?, ?, 'Por Pagar', ?, ?, ?, ?)`, limpiar(desc, 255), in.Comision, s.Hoy().Format("2006-01-02"), vendedor, idCredito, a.IDUsuario, TipoGastoComision); err != nil {
				return err
			}
		}

		return s.auditar(ctx, tx, a, "VENTA CREADA", fmt.Sprintf("Factura por %s a nombre de %s (crédito %d)", FmtCOP(in.Precio), cli.S("nombre_completo"), idCredito))
	})
	if err != nil {
		return 0, err
	}
	return idCredito, nil
}

// aporteACaja dice cuánto sumó un pago a la caja general cuando se registró.
// Todos suman su valor, salvo las cuotas de créditos vendidos a un fondo
// externo, que nunca entraron a la caja de DaTo.
func aporteACaja(motivo, propietario string, monto float64) float64 {
	if motivo == MotivoCuotas && propietario == PropietarioFondo {
		return 0
	}
	return monto
}

// AnularVenta marca la venta como anulada, con motivo, fecha y usuario, sin
// borrar nada (decisión 8), y deja la caja exactamente como estaba antes de
// la venta: resta lo que cada pago había sumado, devuelve la comisión si ya
// se había pagado y regresa los equipos a bodega.
func (s *Servicio) AnularVenta(ctx context.Context, a Actor, idCredito int64, motivo string) error {
	motivo = limpiar(motivo, 255)
	if len([]rune(motivo)) < 5 {
		return invalido("Escribe el motivo de la anulación (mínimo 5 letras).")
	}
	return s.DB.Tx(ctx, func(tx *sql.Tx) error {
		c, err := db.Una(ctx, tx, `
			SELECT c.id_credito, c.anulado, c.propietario_cartera, cl.nombre_completo
			FROM Creditos c JOIN Clientes cl ON c.id_cliente = cl.id_cliente
			WHERE c.id_credito = ? FOR UPDATE`, idCredito)
		if err != nil {
			return err
		}
		if c == nil {
			return noExiste("La venta #%d no existe.", idCredito)
		}
		if c.B("anulado") {
			return conflicto("La venta #%d ya estaba anulada.", idCredito)
		}
		propietario := c.S("propietario_cartera")

		pagos, err := db.Todas(ctx, tx, `SELECT id_pago, monto_recibido, motivo_ingreso FROM Pagos WHERE id_credito = ? AND anulado = 0 FOR UPDATE`, idCredito)
		if err != nil {
			return err
		}
		var aRestar float64
		for _, p := range pagos {
			aRestar += aporteACaja(p.S("motivo_ingreso"), propietario, p.F("monto_recibido"))
		}
		if err := moverCajaGeneral(ctx, tx, -aRestar); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE Pagos SET anulado = 1, anulado_por = ?, anulado_en = NOW(), motivo_anulacion = ? WHERE id_credito = ? AND anulado = 0`,
			a.IDUsuario, "Venta anulada: "+motivo, idCredito); err != nil {
			return err
		}

		// Comisiones: la que ya se pagó salió de la caja, así que vuelve a ella.
		gastos, err := db.Todas(ctx, tx, `SELECT id_gasto, monto, estado_pago FROM Gastos_Operativos WHERE id_credito = ? AND anulado = 0 FOR UPDATE`, idCredito)
		if err != nil {
			return err
		}
		var comisionDevuelta float64
		for _, g := range gastos {
			if g.S("estado_pago") == "Pagado" {
				comisionDevuelta += g.F("monto")
			}
		}
		if err := moverCajaGeneral(ctx, tx, comisionDevuelta); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE Gastos_Operativos SET anulado = 1, anulado_por = ?, anulado_en = NOW() WHERE id_credito = ? AND anulado = 0`, a.IDUsuario, idCredito); err != nil {
			return err
		}

		// Los equipos vuelven a bodega.
		if _, err := tx.ExecContext(ctx, `
			UPDATE Inventario SET estado = 'Disponible'
			WHERE estado = 'Vendido' AND imei IN (SELECT imei FROM Creditos_Items WHERE id_credito = ?)`, idCredito); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `UPDATE Creditos SET anulado = 1, estado = ?, anulado_por = ?, anulado_en = NOW(), motivo_anulacion = ? WHERE id_credito = ?`,
			EstadoAnulado, a.IDUsuario, motivo, idCredito); err != nil {
			return err
		}

		detalle := fmt.Sprintf("Anuló el crédito %d del cliente %s. Salió de caja %s", idCredito, c.S("nombre_completo"), FmtCOP(aRestar))
		if comisionDevuelta > 0 {
			detalle += fmt.Sprintf("; volvió a caja la comisión pagada %s", FmtCOP(comisionDevuelta))
		}
		return s.auditar(ctx, tx, a, "VENTA ANULADA", detalle+". Motivo: "+motivo)
	})
}

// OpcionesVenta son las listas del formulario de ventas.
type OpcionesVenta struct {
	Clientes   []db.Fila
	Equipos    []db.Fila
	Retomas    []db.Fila
	Vendedores []string
	Cuentas    []Opcion
}

// OpcionesDeVenta carga clientes, equipos disponibles, retomas libres,
// vendedores y cuentas.
func (s *Servicio) OpcionesDeVenta(ctx context.Context) (*OpcionesVenta, error) {
	o := &OpcionesVenta{}
	var err error
	if o.Clientes, err = db.Todas(ctx, s.DB.SQL, `SELECT id_cliente, documento, nombre_completo FROM Clientes ORDER BY nombre_completo ASC`); err != nil {
		return nil, err
	}
	if o.Equipos, err = db.Todas(ctx, s.DB.SQL, `
		SELECT imei, categoria, marca, modelo, color, costo_adquisicion, precio_venta_contado, tipo_ingreso
		FROM Inventario WHERE estado = 'Disponible' AND eliminado = 0 ORDER BY categoria, marca, modelo`); err != nil {
		return nil, err
	}
	if o.Retomas, err = db.Todas(ctx, s.DB.SQL, `
		SELECT i.imei, i.marca, i.modelo, i.costo_adquisicion
		FROM Inventario i
		WHERE i.estado = 'Disponible' AND i.eliminado = 0 AND i.tipo_ingreso = 'Retoma'
		  AND NOT EXISTS (SELECT 1 FROM Creditos c WHERE c.imei_retoma = i.imei AND c.anulado = 0)
		ORDER BY i.marca, i.modelo`); err != nil {
		return nil, err
	}
	vend, err := db.Todas(ctx, s.DB.SQL, `SELECT nombre FROM Vendedores ORDER BY nombre ASC`)
	if err != nil {
		return nil, err
	}
	for _, v := range vend {
		o.Vendedores = append(o.Vendedores, v.S("nombre"))
	}
	if o.Cuentas, err = s.Cuentas(ctx); err != nil {
		return nil, err
	}
	return o, nil
}

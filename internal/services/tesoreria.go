package services

import (
	"context"
	"sort"
	"time"

	"github.com/judafago98/dato/internal/db"
)

// Panel reúne las cifras del Panel Principal. Las fórmulas son las de
// app.py:561-632, con el capital inicial tomado de la configuración y con los
// registros anulados o eliminados fuera de las sumas.
type Panel struct {
	CapitalInicial float64

	// Tesorería: la caja oficial (decisión 1 y respuesta de David).
	RecaudoTotal     float64
	RecaudoDaTo      float64
	RecaudoFondo     float64
	Entradas         float64
	ComprasTotales   float64
	ComprasCapIni    float64
	Recompras        float64
	GastosFijos      float64
	GastosSociosCaja float64
	AhorroCadenas    float64
	GastosOperativos float64 // fijos + socios + cadenas
	ComisionesPagas  float64
	Salidas          float64
	Caja             float64 // "liquidez_banco": la cifra oficial

	// Control: suma de bolsillos contra la caja oficial.
	SumaBolsillos float64
	Diferencia    float64

	// P&G de la operación propia.
	MargenComercial float64
	MargenIntereses float64
	GananciaBruta   float64
	CostoFondeo     float64
	GastosPG        float64
	UtilidadNeta    float64

	// Patrimonio.
	Bodega           float64
	Cartera          float64
	ComisionesXPagar float64
	DeudasFondeo     float64
	Pasivos          float64
	Patrimonio       float64

	// Ganancia sobre la inversión inicial (decisión 14).
	Ganancia        float64
	Rendimiento     float64 // porcentaje
	TotalFinanciado float64
	VecesRotado     float64

	// Mora con la regla única (decisión 13).
	CreditosEnMora  int
	CreditosActivos int

	// Fondo externo (decisión 11).
	PorEntregarFondo float64
}

const sqlPanel = `
SELECT
	(SELECT SUM(CASE WHEN IFNULL(c.propietario_cartera, 'DaTo') = 'Fondo Externo'
		THEN IFNULL((SELECT SUM(monto_recibido) FROM Pagos p WHERE p.id_credito = c.id_credito AND p.anulado = 0 AND p.motivo_ingreso IN ('Cruce Retoma Bodega', 'Abono Inicial (Factura)', 'Venta de Cartera a Externo')), 0)
		ELSE IFNULL((SELECT SUM(monto_recibido) FROM Pagos p WHERE p.id_credito = c.id_credito AND p.anulado = 0 AND p.motivo_ingreso != 'Venta de Cartera a Externo'), 0) END)
		FROM Creditos c WHERE c.anulado = 0) AS recaudo_total_operativo,
	(SELECT SUM(IFNULL((SELECT SUM(monto_recibido) FROM Pagos p WHERE p.id_credito = c.id_credito AND p.anulado = 0 AND p.motivo_ingreso != 'Venta de Cartera a Externo'), 0))
		FROM Creditos c WHERE c.anulado = 0 AND IFNULL(c.propietario_cartera, 'DaTo') = 'DaTo') AS recaudo_dato,
	(SELECT SUM(IFNULL((SELECT SUM(monto_recibido) FROM Pagos p WHERE p.id_credito = c.id_credito AND p.anulado = 0 AND p.motivo_ingreso IN ('Cruce Retoma Bodega', 'Abono Inicial (Factura)', 'Venta de Cartera a Externo')), 0))
		FROM Creditos c WHERE c.anulado = 0 AND c.propietario_cartera = 'Fondo Externo') AS recaudo_fondo,
	(SELECT IFNULL(SUM(costo_adquisicion), 0) FROM Inventario WHERE eliminado = 0 AND (estado = 'Disponible' OR (estado IS NULL AND costo_adquisicion > 0))) AS bodega,
	(SELECT IFNULL(SUM(costo_adquisicion), 0) FROM Inventario WHERE eliminado = 0 AND costo_adquisicion > 0) AS compras_totales,
	(SELECT IFNULL(SUM(monto), 0) FROM Gastos_Operativos WHERE anulado = 0 AND tipo_gasto NOT IN ('Gasto Operativo', 'Costo Financiero (Pago a Socios)', 'Aporte a Cadena / Fondo Fijo')) AS g_fijos,
	(SELECT IFNULL(SUM(monto), 0) FROM Gastos_Operativos WHERE anulado = 0 AND tipo_gasto = 'Gasto Operativo' AND estado_pago = 'Pagado') AS g_comis_pagadas,
	(SELECT IFNULL(SUM(monto), 0) FROM Gastos_Operativos WHERE anulado = 0 AND tipo_gasto = 'Gasto Operativo' AND estado_pago = 'Por Pagar') AS comis_por_pagar,
	(SELECT IFNULL(SUM(monto), 0) FROM Gastos_Operativos WHERE anulado = 0 AND tipo_gasto = 'Aporte a Cadena / Fondo Fijo') AS total_ahorro_cadenas,
	(SELECT IFNULL(SUM(monto_total_pagar - saldo_pendiente), 0) FROM Deudas_Fondeo) AS g_socios_caja,
	(SELECT IFNULL(SUM(monto_total_pagar - monto_prestado), 0) FROM Deudas_Fondeo) AS g_socios_pg,
	(SELECT IFNULL(SUM(saldo_pendiente), 0) FROM Deudas_Fondeo) AS deudas_fondeo,
	(SELECT SUM((c.valor_cuota * c.plazo_meses) - IFNULL((SELECT SUM(monto_recibido) FROM Pagos p WHERE p.id_credito = c.id_credito AND p.anulado = 0 AND p.motivo_ingreso NOT IN ('Abono Inicial (Factura)', 'Cruce Retoma Bodega', 'Ingreso Retoma Bodega', 'Venta de Cartera a Externo')), 0))
		FROM Creditos c WHERE c.anulado = 0 AND c.estado = 'Activo' AND IFNULL(c.propietario_cartera, 'DaTo') = 'DaTo') AS cartera_proyectada,
	(SELECT SUM(c.precio_venta - IFNULL((SELECT SUM(i.costo_adquisicion) FROM Creditos_Items ci JOIN Inventario i ON ci.imei = i.imei WHERE ci.id_credito = c.id_credito), 0))
		FROM Creditos c WHERE c.anulado = 0 AND IFNULL(c.propietario_cartera, 'DaTo') = 'DaTo') AS margen_comercial,
	(SELECT SUM((c.valor_cuota * c.plazo_meses) - c.monto_financiado) FROM Creditos c WHERE c.anulado = 0 AND IFNULL(c.propietario_cartera, 'DaTo') = 'DaTo') AS margen_intereses,
	(SELECT IFNULL(SUM(monto_financiado), 0) FROM Creditos WHERE anulado = 0) AS total_financiado,
	(SELECT IFNULL(SUM(saldo_actual), 0) FROM Bolsas_Capital) AS suma_bolsillos`

// calcularPanel aplica la matemática de app.py:593-632 a la fila de sumas.
func calcularPanel(f db.Fila, capIni float64) *Panel {
	p := &Panel{CapitalInicial: capIni}
	p.RecaudoTotal, p.RecaudoDaTo, p.RecaudoFondo = f.F("recaudo_total_operativo"), f.F("recaudo_dato"), f.F("recaudo_fondo")
	p.Entradas = capIni + p.RecaudoTotal

	p.ComprasTotales = f.F("compras_totales")
	p.ComprasCapIni = p.ComprasTotales
	if p.ComprasTotales >= capIni {
		p.ComprasCapIni = capIni
	}
	if p.ComprasTotales > capIni {
		p.Recompras = p.ComprasTotales - p.ComprasCapIni
	}
	p.GastosFijos, p.ComisionesPagas = f.F("g_fijos"), f.F("g_comis_pagadas")
	p.GastosSociosCaja, p.AhorroCadenas = f.F("g_socios_caja"), f.F("total_ahorro_cadenas")
	p.GastosOperativos = p.GastosFijos + p.GastosSociosCaja + p.AhorroCadenas
	p.Salidas = p.ComprasTotales + p.GastosOperativos + p.ComisionesPagas
	p.Caja = p.Entradas - p.Salidas

	p.SumaBolsillos = f.F("suma_bolsillos")
	p.Diferencia = p.Caja - p.SumaBolsillos

	p.MargenComercial, p.MargenIntereses = f.F("margen_comercial"), f.F("margen_intereses")
	p.GananciaBruta = p.MargenComercial + p.MargenIntereses
	p.CostoFondeo = f.F("g_socios_pg")
	p.GastosPG = p.GastosFijos + p.ComisionesPagas + p.CostoFondeo
	p.UtilidadNeta = p.GananciaBruta - p.GastosPG

	p.Bodega, p.Cartera = f.F("bodega"), f.F("cartera_proyectada")
	p.ComisionesXPagar, p.DeudasFondeo = f.F("comis_por_pagar"), f.F("deudas_fondeo")
	p.Pasivos = p.ComisionesXPagar + p.DeudasFondeo
	p.Patrimonio = p.Caja + p.Bodega + p.Cartera + p.AhorroCadenas - p.Pasivos

	p.Ganancia = p.Patrimonio - capIni
	p.TotalFinanciado = f.F("total_financiado")
	if capIni > 0 {
		p.Rendimiento = p.Ganancia / capIni * 100
		p.VecesRotado = p.TotalFinanciado / capIni
	}
	return p
}

// PanelPrincipal calcula todas las cifras del Panel y guarda la foto del
// patrimonio de hoy para la gráfica mensual.
func (s *Servicio) PanelPrincipal(ctx context.Context) (*Panel, error) {
	f, err := db.Una(ctx, s.DB.SQL, sqlPanel)
	if err != nil {
		return nil, err
	}
	p := calcularPanel(f, s.Cfg.CapitalInicial)

	todos, enMora, err := s.Cartera(ctx)
	if err != nil {
		return nil, err
	}
	p.CreditosActivos, p.CreditosEnMora = len(todos), len(enMora)

	fondo, err := s.ResumenFondo(ctx)
	if err != nil {
		return nil, err
	}
	p.PorEntregarFondo = fondo.Pendiente

	_, err = s.DB.SQL.ExecContext(ctx, `
		INSERT INTO Patrimonio_Diario (fecha, patrimonio, caja, bodega, cartera, pasivos, actualizado_en) VALUES (?, ?, ?, ?, ?, ?, NOW())
		ON DUPLICATE KEY UPDATE patrimonio = VALUES(patrimonio), caja = VALUES(caja), bodega = VALUES(bodega), cartera = VALUES(cartera), pasivos = VALUES(pasivos), actualizado_en = NOW()`,
		s.Hoy().Format("2006-01-02"), p.Patrimonio, p.Caja, p.Bodega, p.Cartera, p.Pasivos)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// PuntoSerie es un punto de una gráfica mensual.
type PuntoSerie struct {
	Mes   string  `json:"mes"`
	Total float64 `json:"total"`
}

func serie(filas []db.Fila) []PuntoSerie {
	out := make([]PuntoSerie, 0, len(filas))
	for _, f := range filas {
		out = append(out, PuntoSerie{Mes: f.S("mes"), Total: f.F("total")})
	}
	return out
}

// RecaudoMensual es el dinero recaudado por mes de la cartera propia.
func (s *Servicio) RecaudoMensual(ctx context.Context, anio int) ([]PuntoSerie, error) {
	filas, err := db.Todas(ctx, s.DB.SQL, `
		SELECT DATE_FORMAT(p.fecha_pago, '%Y-%m') AS mes, SUM(p.monto_recibido) AS total
		FROM Pagos p LEFT JOIN Creditos c ON p.id_credito = c.id_credito
		WHERE YEAR(p.fecha_pago) = ? AND p.anulado = 0 AND IFNULL(c.anulado, 0) = 0
			AND p.motivo_ingreso NOT IN ('Venta de Cartera a Externo', 'Cruce Retoma Bodega') AND IFNULL(c.propietario_cartera, 'DaTo') = 'DaTo'
		GROUP BY mes ORDER BY mes ASC`, anio)
	if err != nil {
		return nil, err
	}
	return serie(filas), nil
}

// ProyeccionCobro es la cuota esperada por mes de la cartera propia.
func (s *Servicio) ProyeccionCobro(ctx context.Context, anio int) ([]PuntoSerie, error) {
	filas, err := db.Todas(ctx, s.DB.SQL, `
		SELECT DATE_FORMAT(DATE_ADD(c.fecha_primera_cuota, INTERVAL seq.n MONTH), '%Y-%m') AS mes, SUM(c.valor_cuota) AS total
		FROM Creditos c CROSS JOIN (SELECT 0 AS n UNION ALL SELECT 1 UNION ALL SELECT 2 UNION ALL SELECT 3 UNION ALL SELECT 4 UNION ALL SELECT 5 UNION ALL SELECT 6 UNION ALL SELECT 7 UNION ALL SELECT 8 UNION ALL SELECT 9 UNION ALL SELECT 10 UNION ALL SELECT 11) seq
		WHERE c.anulado = 0 AND c.estado = 'Activo' AND IFNULL(c.propietario_cartera, 'DaTo') = 'DaTo' AND seq.n < c.plazo_meses
			AND YEAR(DATE_ADD(c.fecha_primera_cuota, INTERVAL seq.n MONTH)) = ?
		GROUP BY mes ORDER BY mes ASC`, anio)
	if err != nil {
		return nil, err
	}
	return serie(filas), nil
}

// PatrimonioMensual devuelve el último patrimonio guardado de cada mes.
func (s *Servicio) PatrimonioMensual(ctx context.Context) ([]PuntoSerie, error) {
	filas, err := db.Todas(ctx, s.DB.SQL, `SELECT fecha, patrimonio FROM Patrimonio_Diario ORDER BY fecha ASC`)
	if err != nil {
		return nil, err
	}
	var out []PuntoSerie
	for _, f := range filas {
		mes := f.T("fecha").Format("2006-01")
		if n := len(out); n > 0 && out[n-1].Mes == mes {
			out[n-1].Total = f.F("patrimonio")
			continue
		}
		out = append(out, PuntoSerie{Mes: mes, Total: f.F("patrimonio")})
	}
	return out, nil
}

// Balance es el Balance General de Reportes (app.py:2086-2120). Usa otro
// método que el Panel y por eso su efectivo no coincide con la caja oficial.
type Balance struct {
	CapitalInicial  float64
	IngresosPropios float64
	Bodega          float64
	Compras         float64
	GastosFijos     float64
	Comisiones      float64
	GastosSocios    float64
	Cartera         float64
	Liquidez        float64
	SaldoOperativo  float64
	PasivoFondeo    float64
	PasivoGastos    float64
	Pasivos         float64
	Activos         float64
	Patrimonio      float64
	Utilidad        float64
}

// BalanceGeneral calcula el balance con el método de Reportes.
func (s *Servicio) BalanceGeneral(ctx context.Context) (*Balance, error) {
	f, err := db.Una(ctx, s.DB.SQL, `
		SELECT
			(SELECT IFNULL(SUM(p.monto_recibido), 0) FROM Pagos p LEFT JOIN Creditos c ON p.id_credito = c.id_credito
				WHERE p.anulado = 0 AND IFNULL(c.anulado, 0) = 0 AND p.motivo_ingreso NOT IN ('Venta de Cartera a Externo', 'Cruce Retoma Bodega') AND (c.propietario_cartera = 'DaTo' OR c.propietario_cartera IS NULL)) AS ing_propios,
			(SELECT IFNULL(SUM(costo_adquisicion), 0) FROM Inventario WHERE eliminado = 0 AND (estado = 'Disponible' OR (estado IS NULL AND costo_adquisicion > 0))) AS bodega,
			(SELECT IFNULL(SUM(costo_adquisicion), 0) FROM Inventario WHERE eliminado = 0 AND costo_adquisicion > 0) AS compras,
			(SELECT IFNULL(SUM(monto), 0) FROM Gastos_Operativos WHERE anulado = 0 AND tipo_gasto NOT IN ('Gasto Operativo', 'Costo Financiero (Pago a Socios)')) AS g_fijos,
			(SELECT IFNULL(SUM(monto), 0) FROM Gastos_Operativos WHERE anulado = 0 AND tipo_gasto = 'Gasto Operativo') AS g_comis,
			(SELECT IFNULL(SUM(monto), 0) FROM Gastos_Operativos WHERE anulado = 0 AND tipo_gasto = 'Costo Financiero (Pago a Socios)') AS g_socios,
			(SELECT SUM(c.monto_financiado - IFNULL((SELECT SUM(capital_abonado) FROM Pagos p WHERE p.id_credito = c.id_credito AND p.anulado = 0 AND p.motivo_ingreso NOT IN ('Cruce Retoma Bodega', 'Abono Inicial (Factura)', 'Ingreso Retoma Bodega', 'Venta de Cartera a Externo')), 0))
				FROM Creditos c WHERE c.anulado = 0 AND c.estado = 'Activo' AND c.propietario_cartera = 'DaTo') AS cartera,
			(SELECT IFNULL(SUM(saldo_pendiente), 0) FROM Deudas_Fondeo) AS deu,
			(SELECT IFNULL(SUM(monto), 0) FROM Gastos_Operativos WHERE anulado = 0 AND estado_pago = 'Por Pagar') AS gas_pend`)
	if err != nil {
		return nil, err
	}
	b := &Balance{CapitalInicial: s.Cfg.CapitalInicial}
	b.IngresosPropios, b.Bodega, b.Compras = f.F("ing_propios"), f.F("bodega"), f.F("compras")
	b.GastosFijos, b.Comisiones, b.GastosSocios, b.Cartera = f.F("g_fijos"), f.F("g_comis"), f.F("g_socios"), f.F("cartera")
	b.Liquidez = b.CapitalInicial + b.IngresosPropios - b.Compras - b.GastosFijos - b.Comisiones - b.GastosSocios
	b.SaldoOperativo = b.Liquidez + b.Bodega
	b.PasivoFondeo, b.PasivoGastos = f.F("deu"), f.F("gas_pend")
	b.Pasivos = b.PasivoFondeo + b.PasivoGastos
	b.Activos = b.Liquidez + b.Bodega + b.Cartera
	b.Patrimonio = b.Activos - b.Pasivos
	b.Utilidad = b.Patrimonio - b.CapitalInicial
	return b, nil
}

// RadarDIAN suma lo que entró a cada cuenta bancaria en el año. A diferencia
// de la aplicación anterior no cuenta los cruces de retoma (no son dinero que
// entre al banco), deja fuera lo anulado y ordena de mayor a menor.
func (s *Servicio) RadarDIAN(ctx context.Context, anio int) ([]db.Fila, error) {
	return db.Todas(ctx, s.DB.SQL, `
		SELECT cb.nombre_cuenta AS cuenta, SUM(t.monto) AS total, COUNT(*) AS movimientos
		FROM (
			SELECT id_cuenta, monto_recibido AS monto FROM Pagos WHERE YEAR(fecha_pago) = ? AND anulado = 0 AND motivo_ingreso NOT IN ('Cruce Retoma Bodega', 'Ingreso Retoma Bodega')
			UNION ALL
			SELECT id_cuenta, monto_prestado AS monto FROM Deudas_Fondeo WHERE YEAR(fecha_prestamo) = ?
		) AS t
		JOIN Cuentas_Bancarias cb ON t.id_cuenta = cb.id_cuenta
		GROUP BY cb.nombre_cuenta
		ORDER BY total DESC`, anio, anio)
}

// FilaROI es la rentabilidad de un bolsillo.
type FilaROI struct {
	Bolsillo string
	Costo    float64
	Venta    float64
	Ganancia float64
	ROI      float64
	Equipos  int
}

// ROIPorInversor reparte el precio de cada venta entre sus equipos en
// proporción al costo de cada uno. La aplicación anterior le sumaba el precio
// completo de la venta a cada equipo, y contaba dos veces las ventas con
// varios equipos.
func (s *Servicio) ROIPorInversor(ctx context.Context) ([]FilaROI, error) {
	filas, err := db.Todas(ctx, s.DB.SQL, `
		SELECT b.id_bolsa, b.nombre_bolsa, cr.id_credito, cr.precio_venta, i.costo_adquisicion
		FROM Bolsas_Capital b
		JOIN Inventario i ON b.id_bolsa = i.id_bolsa
		JOIN Creditos_Items ci ON i.imei = ci.imei
		JOIN Creditos cr ON ci.id_credito = cr.id_credito
		WHERE cr.anulado = 0 AND i.eliminado = 0
		ORDER BY b.id_bolsa`)
	if err != nil {
		return nil, err
	}
	costoVenta, itemsVenta := map[int64]float64{}, map[int64]int{}
	for _, f := range filas {
		costoVenta[f.I("id_credito")] += f.F("costo_adquisicion")
		itemsVenta[f.I("id_credito")]++
	}
	// Nota: el costo total de la venta incluye solo equipos con bolsillo; es el caso normal.
	porBolsa := map[int64]*FilaROI{}
	var orden []int64
	for _, f := range filas {
		id := f.I("id_bolsa")
		r := porBolsa[id]
		if r == nil {
			r = &FilaROI{Bolsillo: f.S("nombre_bolsa")}
			porBolsa[id] = r
			orden = append(orden, id)
		}
		idc, costo := f.I("id_credito"), f.F("costo_adquisicion")
		parte := 1 / float64(itemsVenta[idc])
		if costoVenta[idc] > 0 {
			parte = costo / costoVenta[idc]
		}
		r.Costo += costo
		r.Venta += f.F("precio_venta") * parte
		r.Equipos++
	}
	out := make([]FilaROI, 0, len(orden))
	for _, id := range orden {
		r := porBolsa[id]
		r.Ganancia = r.Venta - r.Costo
		if r.Costo > 0 {
			r.ROI = RedondearN(r.Ganancia/r.Costo*100, 1)
		}
		out = append(out, *r)
	}
	return out, nil
}

// MovimientoLibro es un renglón del Libro Diario.
type MovimientoLibro struct {
	Fecha     time.Time
	SinFecha  bool
	Tipo      string
	Categoria string
	Detalle   string
	Ingreso   float64
	Egreso    float64
	Saldo     float64
}

// LibroDiario une todos los movimientos de dinero en orden de fecha, con el
// saldo acumulado (app.py:2220-2236), sin los registros anulados.
func (s *Servicio) LibroDiario(ctx context.Context) ([]MovimientoLibro, error) {
	filas, err := db.Todas(ctx, s.DB.SQL, `
		SELECT DATE(fecha_pago) AS fecha, 1 AS orden, 'Ingreso' AS tipo, motivo_ingreso AS categoria, CONCAT('Crédito #', id_credito) AS detalle, monto_recibido AS ingreso, 0 AS egreso FROM Pagos WHERE anulado = 0
		UNION ALL
		SELECT DATE(fecha_prestamo), 2, 'Ingreso', motivo_ingreso, prestamista, monto_prestado, 0 FROM Deudas_Fondeo
		UNION ALL
		SELECT DATE(fecha_compra), 3, 'Egreso', 'Compra de Bodega', CONCAT(cantidad, 'x ', IFNULL(marca, ''), ' ', IFNULL(modelo, '')), 0, (costo_adquisicion * cantidad) FROM Inventario WHERE costo_adquisicion > 0 AND eliminado = 0
		UNION ALL
		SELECT DATE(fecha_gasto), 4, 'Egreso', tipo_gasto, descripcion, 0, monto FROM Gastos_Operativos WHERE anulado = 0
		UNION ALL
		SELECT DATE(fecha_pago), 5, 'Egreso', 'Retorno a Socio', CONCAT('Pago Deuda #', id_deuda), 0, monto_pagado FROM Pagos_Deuda`)
	if err != nil {
		return nil, err
	}
	out := make([]MovimientoLibro, 0, len(filas))
	orden := make([]int64, 0, len(filas))
	for _, f := range filas {
		out = append(out, MovimientoLibro{Fecha: f.T("fecha"), SinFecha: f.Nulo("fecha"), Tipo: f.S("tipo"), Categoria: f.S("categoria"), Detalle: f.S("detalle"), Ingreso: f.F("ingreso"), Egreso: f.F("egreso")})
		orden = append(orden, f.I("orden"))
	}
	idx := make([]int, len(out))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool {
		x, y := out[idx[a]], out[idx[b]]
		if !x.Fecha.Equal(y.Fecha) {
			return x.Fecha.Before(y.Fecha)
		}
		return orden[idx[a]] < orden[idx[b]]
	})
	ordenado := make([]MovimientoLibro, len(out))
	var saldo float64
	for i, j := range idx {
		m := out[j]
		saldo += m.Ingreso - m.Egreso
		m.Saldo = saldo
		ordenado[i] = m
	}
	return ordenado, nil
}

package services

import (
	"fmt"
	"time"
)

// Estados de una cuota dentro del plan.
const (
	CuotaPagada    = "pagada"
	CuotaParcial   = "parcial"
	CuotaPendiente = "pendiente"
)

// DatosPlan es lo que necesita el plan de pagos de un crédito. Los pagos y el
// capital abonado ya vienen filtrados (sin anulados y sin los movimientos que
// no son cuotas) por quien los consulta.
type DatosPlan struct {
	MontoFinanciado    float64
	Tasa               float64 // fracción mensual: 0.03
	Plazo              int
	ValorCuota         float64
	ValorCuotaOriginal float64 // 0 si la base no lo tiene
	PrimeraCuota       time.Time
	Pagos              []PagoPlan  // pagos de cuotas en orden de fecha
	CapitalAbonado     float64     // suma de capital_abonado
	Programadas        []CuotaProg // solo Plan Separé
}

// PagoPlan es un pago de cuota.
type PagoPlan struct {
	Monto float64
	Fecha time.Time
}

// CuotaProg es una cuota pactada a mano en un Plan Separé.
type CuotaProg struct {
	Numero      int
	Monto       float64
	Vencimiento time.Time
}

// FilaPlan es una línea del plan de pagos.
type FilaPlan struct {
	Cuota       string    `json:"cuota"`
	Vencimiento string    `json:"vencimiento"`
	Valor       float64   `json:"valor"`
	ValorTexto  string    `json:"valor_texto"`
	Estado      string    `json:"estado"`     // texto para mostrar
	Codigo      string    `json:"codigo"`     // pagada, parcial o pendiente
	FechaPago   string    `json:"fecha_pago"` // "---" si no aplica
	Vence       time.Time `json:"-"`
}

// SaldoCapital es la deuda de capital del crédito.
func (d DatosPlan) SaldoCapital() float64 { return d.MontoFinanciado - d.CapitalAbonado }

// GenerarPlan reconstruye el plan de pagos repartiendo, en orden, todo lo
// pagado entre las cuotas. Es la misma lógica de generar_plan_pagos_real
// (app.py:164-233): no existe un vínculo guardado entre cada pago y su cuota.
func GenerarPlan(d DatosPlan) []FilaPlan {
	var pagadoTotal float64
	for _, p := range d.Pagos {
		pagadoTotal += p.Monto
	}
	pazYSalvo := PazYSalvo(d.SaldoCapital(), d.Tasa)

	fechaPago := func(i int) string {
		if i < len(d.Pagos) {
			return d.Pagos[i].Fecha.Format("2006-01-02")
		}
		return "---"
	}

	var plan []FilaPlan
	acum := pagadoTotal

	if len(d.Programadas) > 0 {
		for idx, c := range d.Programadas {
			esperado := c.Monto
			f := FilaPlan{
				Cuota:       fmt.Sprintf("Número %d", c.Numero),
				Vencimiento: c.Vencimiento.Format("2006-01-02"),
				Vence:       c.Vencimiento,
				Valor:       esperado,
				ValorTexto:  FmtCOP(esperado),
			}
			switch {
			case acum >= esperado:
				f.Estado, f.Codigo = "Pagada", CuotaPagada
				acum -= esperado
				f.FechaPago = fechaPago(idx)
			case acum > 0:
				f.Estado, f.Codigo = fmt.Sprintf("Abono Parcial (%s)", FmtCOP(acum)), CuotaParcial
				acum = 0
				f.FechaPago = fechaPago(idx)
			default:
				f.Estado, f.Codigo, f.FechaPago = "Pendiente", CuotaPendiente, "---"
			}
			plan = append(plan, f)
		}
		return plan
	}

	vOrig := d.ValorCuotaOriginal
	if vOrig == 0 {
		vOrig = d.ValorCuota
	}
	vActual := d.ValorCuota
	if d.PrimeraCuota.IsZero() {
		return plan
	}

	for i := 1; i <= d.Plazo; i++ {
		vence := SumarMesesExactos(d.PrimeraCuota, i-1)
		var esperado float64
		f := FilaPlan{Cuota: fmt.Sprintf("Mes %d", i), Vencimiento: vence.Format("2006-01-02"), Vence: vence}

		switch {
		case acum >= vOrig && vOrig > 0:
			esperado = vOrig
			f.Estado, f.Codigo = "Pagada", CuotaPagada
			acum -= esperado
			f.FechaPago = fechaPago(i - 1)
		case acum > 0:
			esperado = vActual
			// Tope: nunca se muestra una cuota mayor que lo que falta para quedar a paz y salvo.
			if tope := acum + pazYSalvo; tope < esperado {
				esperado = tope
			}
			if acum >= esperado {
				f.Estado, f.Codigo = "Pagada", CuotaPagada
				acum -= esperado
			} else {
				f.Estado, f.Codigo = fmt.Sprintf("Abono Parcial (%s)", FmtCOP(acum)), CuotaParcial
				acum = 0
			}
			f.FechaPago = fechaPago(i - 1)
		default:
			esperado = vActual
			if pazYSalvo < esperado {
				esperado = pazYSalvo
			}
			f.Estado, f.Codigo, f.FechaPago = "Pendiente", CuotaPendiente, "---"
		}

		if esperado >= 1 {
			f.Valor, f.ValorTexto = esperado, FmtCOP(esperado)
			plan = append(plan, f)
		}
	}
	return plan
}

// CuotasPagadas cuenta las cuotas completas del plan.
func CuotasPagadas(plan []FilaPlan) int {
	n := 0
	for _, f := range plan {
		if f.Codigo == CuotaPagada {
			n++
		}
	}
	return n
}

// Mora describe el atraso de un crédito según la regla única acordada
// (decisión 13): está en mora quien tiene una cuota vencida y sin pagar.
type Mora struct {
	EnMora      bool
	Dias        int       // días desde el vencimiento de la cuota más antigua sin cubrir
	Vencimiento time.Time // fecha de esa cuota
	Cuota       string
}

// CalcularMora busca la cuota más antigua que no está pagada completa y, si
// ya venció, cuenta los días de atraso hasta hoy.
func CalcularMora(plan []FilaPlan, hoy time.Time) Mora {
	hoy = time.Date(hoy.Year(), hoy.Month(), hoy.Day(), 0, 0, 0, 0, hoy.Location())
	for _, f := range plan {
		if f.Codigo == CuotaPagada {
			continue
		}
		v := time.Date(f.Vence.Year(), f.Vence.Month(), f.Vence.Day(), 0, 0, 0, 0, hoy.Location())
		if v.Before(hoy) {
			dias := int(hoy.Sub(v).Hours()/24 + 0.5)
			return Mora{EnMora: true, Dias: dias, Vencimiento: v, Cuota: f.Cuota}
		}
		return Mora{Vencimiento: v, Cuota: f.Cuota}
	}
	return Mora{}
}

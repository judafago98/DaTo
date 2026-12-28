// Package services contiene las reglas de negocio de DaTo, sin HTTP.
//
// Las fórmulas de este archivo reproducen, operación por operación, las de la
// aplicación anterior (app.py). La igualdad no se supone: se comprueba con los
// casos de tests/paridad/golden, generados ejecutando las fórmulas originales
// en Python.
package services

import (
	"math"
	"strconv"
	"time"
)

// RedondearPar equivale a round(x) de Python: redondea al entero más cercano
// y, en el empate exacto (x,5), al par. No es lo mismo que math.Round.
func RedondearPar(x float64) float64 { return math.RoundToEven(x) }

// RedondearN equivale a round(x, n) de Python, que redondea correctamente el
// valor binario exacto del número (no multiplica por 10^n).
func RedondearN(x float64, n int) float64 {
	v, err := strconv.ParseFloat(strconv.FormatFloat(x, 'f', n, 64), 64)
	if err != nil {
		return x
	}
	return v
}

// CuotaExacta es la cuota fija del sistema francés sin redondear.
// tasaPct es el porcentaje mensual (3 significa 3 %). app.py:760 y 1337.
func CuotaExacta(capital, tasaPct float64, plazo int) float64 {
	if plazo <= 0 {
		return 0
	}
	if tasaPct > 0 {
		im := tasaPct / 100.0
		p := math.Pow(1+im, float64(plazo))
		return capital * (im * p) / (p - 1)
	}
	return capital / float64(plazo)
}

// CuotaFija es la cuota que se guarda en una venta: int(round(cuota)).
func CuotaFija(capital, tasaPct float64, plazo int) int64 {
	return int64(RedondearPar(CuotaExacta(capital, tasaPct, plazo)))
}

// CuotaParaSaldo recalcula la cuota para un saldo y un número de meses, con la
// tasa como fracción (0.03). app.py:1610-1615.
func CuotaParaSaldo(saldo, tasa float64, meses int) int64 {
	if meses < 1 {
		meses = 1
	}
	var cuota float64
	if tasa > 0 {
		p := math.Pow(1+tasa, float64(meses))
		cuota = saldo * (tasa * p) / (p - 1)
	} else {
		cuota = saldo / float64(meses)
	}
	return int64(RedondearPar(cuota))
}

// SumarMesesExactos suma meses a una fecha conservando el día cuando existe
// y usando el último día del mes cuando no (31 de enero + 1 mes = 28 o 29 de
// febrero). app.py:157-162.
func SumarMesesExactos(base time.Time, meses int) time.Time {
	mes := int(base.Month()) - 1 + meses
	anio := base.Year() + floorDiv(mes, 12)
	mes = floorMod(mes, 12) + 1
	ultimo := time.Date(anio, time.Month(mes)+1, 0, 0, 0, 0, 0, base.Location()).Day()
	dia := base.Day()
	if dia > ultimo {
		dia = ultimo
	}
	return time.Date(anio, time.Month(mes), dia, 0, 0, 0, 0, base.Location())
}

func floorDiv(a, b int) int {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

func floorMod(a, b int) int { return a - floorDiv(a, b)*b }

// Imputacion es el reparto de un pago entre interés y capital.
type Imputacion struct {
	Interes        float64 // interés del mes sobre el saldo, redondeado a 2 decimales
	InteresCobrado float64 // lo que de verdad se cobra de interés: min(monto, interés)
	Capital        float64 // lo que baja la deuda
	SaldoNuevo     float64
}

// ImputarPago aplica la prelación vigente: primero el interés de un mes
// completo sobre el saldo y el resto a capital. Si el pago no alcanza a
// cubrir el interés, todo va a interés. app.py:1581-1589.
func ImputarPago(saldo, tasa, monto float64) Imputacion {
	interes := RedondearN(float64(saldo*tasa), 2)
	capital := 0.0
	if monto > interes {
		capital = monto - interes
	}
	return Imputacion{
		Interes:        interes,
		InteresCobrado: math.Min(monto, interes),
		Capital:        capital,
		SaldoNuevo:     saldo - capital,
	}
}

// PazYSalvo es lo que debe pagar el cliente para liquidar hoy: saldo de
// capital más un mes de interés, nunca negativo. app.py:176-178.
func PazYSalvo(saldo, tasa float64) float64 {
	pys := saldo + float64(saldo*tasa)
	if pys < 0 {
		return 0
	}
	return pys
}

// mesesTeoricos despeja el número de cuotas que faltan para amortizar un
// saldo con una cuota dada. Devuelve false cuando la cuota no alcanza a
// cubrir el interés (no hay solución).
func mesesTeoricos(saldo, tasa, cuota float64) (float64, bool) {
	valor := 1 - (tasa * saldo / cuota)
	if valor <= 0 {
		return 0, false
	}
	return -math.Log(valor) / math.Log(1+tasa), true
}

// MesesRestantes cuenta las cuotas que faltan como lo muestra el portal:
// hacia arriba, tras redondear a 4 decimales. app.py:377-391.
func MesesRestantes(saldo, tasa, cuota float64) int {
	var meses int
	switch {
	case tasa > 0 && cuota > 0:
		if m, ok := mesesTeoricos(saldo, tasa, cuota); ok {
			meses = int(math.Ceil(RedondearN(m, 4)))
		} else {
			meses = 1
		}
	case tasa == 0 && cuota > 0:
		meses = int(math.Ceil(RedondearN(saldo/cuota, 4)))
	}
	if meses < 0 {
		meses = 0
	}
	return meses
}

// MesesRedondeados cuenta las cuotas que faltan con redondeo al más cercano,
// como lo hacía el recálculo de cuota. Si no se puede calcular devuelve el
// plazo original. app.py:1598-1605.
func MesesRedondeados(saldo, tasa, cuota float64, plazoOriginal int) int {
	meses := plazoOriginal
	switch {
	case tasa > 0 && cuota > 0:
		if m, ok := mesesTeoricos(saldo, tasa, cuota); ok {
			meses = int(RedondearPar(m))
		}
	case tasa == 0 && cuota > 0:
		meses = int(RedondearPar(saldo / cuota))
	}
	return meses
}

// CuotaReducidaLegado reproduce el recálculo antiguo, con su error conocido:
// estimaba los meses con el saldo ya abonado y además restaba uno, así que la
// cuota "reducida" terminaba igual o más alta. Se conserva solo para la
// prueba de paridad; la aplicación usa ReducirCuota. app.py:1595-1615.
func CuotaReducidaLegado(saldoNuevo, tasa, cuotaActual float64, plazoOriginal int) int64 {
	meses := MesesRedondeados(saldoNuevo, tasa, cuotaActual, plazoOriginal) - 1
	if meses < 1 {
		meses = 1
	}
	return CuotaParaSaldo(saldoNuevo, tasa, meses)
}

// ReducirCuota calcula la cuota nueva tras un abono extra que busca bajar la
// cuota (decisión 3). La idea es que el cliente termine en la misma fecha
// pagando menos cada mes:
//
//  1. Se cuentan las cuotas que faltaban antes de este pago, con el saldo
//     anterior y la cuota vigente.
//  2. Si el pago cubre al menos la cuota vigente, cuenta como una de ellas.
//  3. El saldo nuevo se reparte entre las cuotas que quedan.
//
// Devuelve la cuota nueva y el número de cuotas restantes.
func ReducirCuota(saldoAntes, saldoNuevo, tasa, cuotaActual, monto float64, plazoOriginal int) (int64, int) {
	meses := MesesRedondeados(saldoAntes, tasa, cuotaActual, plazoOriginal)
	if cuotaActual > 0 && monto >= cuotaActual {
		meses--
	}
	if meses < 1 {
		meses = 1
	}
	return CuotaParaSaldo(saldoNuevo, tasa, meses), meses
}

// FmtCOP da formato de pesos colombianos como la aplicación anterior: punto
// para miles y apóstrofo para millones ($1'250.000). Trunca los decimales.
// app.py:126-136.
func FmtCOP(val float64) string {
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return "$0"
	}
	n := int64(val) // int(float(val)) trunca hacia cero
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.FormatInt(n, 10)
	var grupos []string
	for len(s) > 3 {
		grupos = append([]string{s[len(s)-3:]}, grupos...)
		s = s[:len(s)-3]
	}
	grupos = append([]string{s}, grupos...)
	var res string
	switch len(grupos) {
	case 3:
		res = grupos[0] + "'" + grupos[1] + "." + grupos[2]
	case 4:
		res = grupos[0] + "." + grupos[1] + "'" + grupos[2] + "." + grupos[3]
	default:
		res = grupos[0]
		for _, g := range grupos[1:] {
			res += "." + g
		}
	}
	if neg {
		return "-$" + res
	}
	return "$" + res
}

package services

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Estas pruebas leen los casos generados por tests/paridad/generar_golden.py
// (las fórmulas originales de app.py) y exigen el mismo resultado en Go.

func leerGolden(t *testing.T, nombre string, destino any) {
	t.Helper()
	ruta := filepath.Join("..", "..", "tests", "paridad", "golden", nombre)
	datos, err := os.ReadFile(ruta)
	if err != nil {
		t.Fatalf("no se pudo leer %s: %v", ruta, err)
	}
	if err := json.Unmarshal(datos, destino); err != nil {
		t.Fatalf("%s no es JSON válido: %v", nombre, err)
	}
}

// casiIgual compara decimales no redondeados. Las potencias y logaritmos
// pueden diferir en el último dígito binario entre Python (libm) y Go, así
// que se tolera una diferencia relativa de 1e-12 (milésimas de centavo).
func casiIgual(a, b float64) bool {
	if a == b {
		return true
	}
	dif := math.Abs(a - b)
	return dif <= 1e-12*math.Max(math.Abs(a), math.Abs(b)) || dif <= 1e-9
}

func fecha(t *testing.T, s string) time.Time {
	t.Helper()
	f, err := time.Parse("2006-01-02", s)
	if err != nil {
		t.Fatalf("fecha inválida %q", s)
	}
	return f
}

func TestParidadCuota(t *testing.T) {
	var casos []struct {
		Capital  float64 `json:"capital"`
		Tasa     float64 `json:"tasa"`
		Plazo    int     `json:"plazo"`
		Exacta   float64 `json:"exacta"`
		Guardada int64   `json:"guardada"`
		Total    float64 `json:"total"`
		Interes  float64 `json:"interes"`
	}
	leerGolden(t, "cuota.json", &casos)
	if len(casos) == 0 {
		t.Fatal("sin casos")
	}
	exactas := 0
	for _, c := range casos {
		ex := CuotaExacta(c.Capital, c.Tasa, c.Plazo)
		if ex == c.Exacta {
			exactas++
		}
		if !casiIgual(ex, c.Exacta) {
			t.Errorf("cuota exacta cap=%v tasa=%v plazo=%d: Go %v, Python %v", c.Capital, c.Tasa, c.Plazo, ex, c.Exacta)
		}
		g := CuotaFija(c.Capital, c.Tasa, c.Plazo)
		if g != c.Guardada {
			t.Errorf("cuota guardada cap=%v tasa=%v plazo=%d: Go %d, Python %d", c.Capital, c.Tasa, c.Plazo, g, c.Guardada)
		}
		if total := float64(g) * float64(c.Plazo); total != c.Total || total-c.Capital != c.Interes {
			t.Errorf("total e interés cap=%v tasa=%v plazo=%d: Go %v/%v, Python %v/%v", c.Capital, c.Tasa, c.Plazo, total, total-c.Capital, c.Total, c.Interes)
		}
	}
	t.Logf("%d casos; %d cuotas sin redondear idénticas bit a bit", len(casos), exactas)
}

func TestParidadMeses(t *testing.T) {
	var casos []struct {
		Base      string `json:"base"`
		Meses     int    `json:"meses"`
		Resultado string `json:"resultado"`
	}
	leerGolden(t, "meses.json", &casos)
	for _, c := range casos {
		if got := SumarMesesExactos(fecha(t, c.Base), c.Meses).Format("2006-01-02"); got != c.Resultado {
			t.Errorf("%s + %d meses: Go %s, Python %s", c.Base, c.Meses, got, c.Resultado)
		}
	}
}

func TestParidadImputacion(t *testing.T) {
	var casos []struct {
		Saldo      float64 `json:"saldo"`
		Tasa       float64 `json:"tasa"`
		Monto      float64 `json:"monto"`
		Interes    float64 `json:"interes"`
		Capital    float64 `json:"capital"`
		Cobrado    float64 `json:"cobrado"`
		SaldoNuevo float64 `json:"saldo_nuevo"`
		PazYSalvo  float64 `json:"paz_y_salvo"`
	}
	leerGolden(t, "imputacion.json", &casos)
	for _, c := range casos {
		im := ImputarPago(c.Saldo, c.Tasa, c.Monto)
		if im.Interes != c.Interes || im.Capital != c.Capital || im.InteresCobrado != c.Cobrado || im.SaldoNuevo != c.SaldoNuevo {
			t.Errorf("imputación saldo=%v tasa=%v monto=%v: Go %+v, Python interés=%v capital=%v cobrado=%v saldo=%v",
				c.Saldo, c.Tasa, c.Monto, im, c.Interes, c.Capital, c.Cobrado, c.SaldoNuevo)
		}
		if p := PazYSalvo(c.Saldo, c.Tasa); p != c.PazYSalvo {
			t.Errorf("paz y salvo saldo=%v tasa=%v: Go %v, Python %v", c.Saldo, c.Tasa, p, c.PazYSalvo)
		}
	}
}

func TestParidadRestantes(t *testing.T) {
	var casos []struct {
		Saldo    float64 `json:"saldo"`
		Tasa     float64 `json:"tasa"`
		Cuota    float64 `json:"cuota"`
		Plazo    int     `json:"plazo"`
		Portal   int     `json:"restantes_portal"`
		Redondeo int     `json:"meses_redondeados"`
		Legado   int64   `json:"cuota_reducida_legado"`
	}
	leerGolden(t, "restantes.json", &casos)
	for _, c := range casos {
		if got := MesesRestantes(c.Saldo, c.Tasa, c.Cuota); got != c.Portal {
			t.Errorf("cuotas restantes saldo=%v tasa=%v cuota=%v: Go %d, Python %d", c.Saldo, c.Tasa, c.Cuota, got, c.Portal)
		}
		if got := MesesRedondeados(c.Saldo, c.Tasa, c.Cuota, c.Plazo); got != c.Redondeo {
			t.Errorf("meses redondeados saldo=%v tasa=%v cuota=%v: Go %d, Python %d", c.Saldo, c.Tasa, c.Cuota, got, c.Redondeo)
		}
		if got := CuotaReducidaLegado(c.Saldo, c.Tasa, c.Cuota, c.Plazo); got != c.Legado {
			t.Errorf("cuota reducida (regla antigua) saldo=%v tasa=%v cuota=%v: Go %d, Python %d", c.Saldo, c.Tasa, c.Cuota, got, c.Legado)
		}
	}
}

func TestParidadFormato(t *testing.T) {
	var casos []struct {
		Valor float64 `json:"valor"`
		Texto string  `json:"texto"`
	}
	leerGolden(t, "formato.json", &casos)
	for _, c := range casos {
		if got := FmtCOP(c.Valor); got != c.Texto {
			t.Errorf("FmtCOP(%v): Go %q, Python %q", c.Valor, got, c.Texto)
		}
	}
}

func TestParidadPlan(t *testing.T) {
	var casos []struct {
		Credito struct {
			Monto        float64 `json:"monto_financiado"`
			Tasa         float64 `json:"tasa"`
			Plazo        int     `json:"plazo"`
			Cuota        float64 `json:"valor_cuota"`
			CuotaOrig    float64 `json:"valor_cuota_original"`
			PrimeraCuota string  `json:"primera_cuota"`
		} `json:"credito"`
		Pagos []struct {
			Monto float64 `json:"monto"`
			Fecha string  `json:"fecha"`
		} `json:"pagos"`
		Capital     float64 `json:"capital_abonado"`
		Programadas []struct {
			Numero      int     `json:"numero"`
			Monto       float64 `json:"monto"`
			Vencimiento string  `json:"vencimiento"`
		} `json:"programadas"`
		Plan []struct {
			Cuota       string `json:"cuota"`
			Vencimiento string `json:"vencimiento"`
			Valor       string `json:"valor"`
			Estado      string `json:"estado"`
			FechaPago   string `json:"fecha_pago"`
		} `json:"plan"`
	}
	leerGolden(t, "plan.json", &casos)
	for i, c := range casos {
		d := DatosPlan{
			MontoFinanciado: c.Credito.Monto, Tasa: c.Credito.Tasa, Plazo: c.Credito.Plazo,
			ValorCuota: c.Credito.Cuota, ValorCuotaOriginal: c.Credito.CuotaOrig,
			PrimeraCuota: fecha(t, c.Credito.PrimeraCuota), CapitalAbonado: c.Capital,
		}
		for _, p := range c.Pagos {
			d.Pagos = append(d.Pagos, PagoPlan{Monto: p.Monto, Fecha: fecha(t, p.Fecha)})
		}
		for _, p := range c.Programadas {
			d.Programadas = append(d.Programadas, CuotaProg{Numero: p.Numero, Monto: p.Monto, Vencimiento: fecha(t, p.Vencimiento)})
		}
		plan := GenerarPlan(d)
		if len(plan) != len(c.Plan) {
			t.Errorf("caso %d: Go %d filas, Python %d", i, len(plan), len(c.Plan))
			continue
		}
		for j, f := range plan {
			e := c.Plan[j]
			if f.Cuota != e.Cuota || f.Vencimiento != e.Vencimiento || f.ValorTexto != e.Valor || f.Estado != e.Estado || f.FechaPago != e.FechaPago {
				t.Errorf("caso %d fila %d: Go {%s %s %s %s %s}, Python {%s %s %s %s %s}", i, j,
					f.Cuota, f.Vencimiento, f.ValorTexto, f.Estado, f.FechaPago,
					e.Cuota, e.Vencimiento, e.Valor, e.Estado, e.FechaPago)
			}
		}
	}
}

// --- Reglas nuevas acordadas con David (no son de paridad) ---

func TestReducirCuotaBajaLaCuota(t *testing.T) {
	// Crédito de 1.000.000 al 3 % a 6 meses: cuota 184.598.
	cuota := float64(CuotaFija(1000000, 3, 6))
	if cuota != 184598 {
		t.Fatalf("cuota base = %v", cuota)
	}
	// El cliente paga 500.000 para reducir la cuota.
	im := ImputarPago(1000000, 0.03, 500000)
	if im.Interes != 30000 || im.Capital != 470000 || im.SaldoNuevo != 530000 {
		t.Fatalf("imputación inesperada: %+v", im)
	}
	nueva, meses := ReducirCuota(1000000, im.SaldoNuevo, 0.03, cuota, 500000, 6)
	if meses != 5 {
		t.Errorf("deben quedar 5 cuotas (faltaban 6 y este pago cuenta como una), quedaron %d", meses)
	}
	if nueva != 115728 {
		t.Errorf("cuota nueva = %d, se esperaba 115728", nueva)
	}
	if float64(nueva) >= cuota {
		t.Errorf("la cuota debe bajar: antes %v, ahora %d", cuota, nueva)
	}
	// La regla antigua la subía: por eso se cambió.
	if legado := CuotaReducidaLegado(im.SaldoNuevo, 0.03, cuota, 6); float64(legado) <= cuota {
		t.Errorf("la regla antigua debía dar una cuota mayor; dio %d", legado)
	}
}

func TestReducirCuotaAbonoPequenoNoCuentaComoCuota(t *testing.T) {
	cuota := float64(CuotaFija(1000000, 3, 6))
	im := ImputarPago(1000000, 0.03, 100000)
	nueva, meses := ReducirCuota(1000000, im.SaldoNuevo, 0.03, cuota, 100000, 6)
	if meses != 6 {
		t.Errorf("un abono menor que la cuota no descuenta cuotas: quedaron %d", meses)
	}
	if float64(nueva) >= cuota {
		t.Errorf("la cuota debe bajar: %d", nueva)
	}
}

func TestMoraPorVencimiento(t *testing.T) {
	primera := time.Date(2026, 9, 15, 0, 0, 0, 0, time.UTC)
	d := DatosPlan{MontoFinanciado: 1000000, Tasa: 0.03, Plazo: 6, ValorCuota: 184598, ValorCuotaOriginal: 184598, PrimeraCuota: primera}
	// Sin pagos: la primera cuota venció el 15 de septiembre.
	m := CalcularMora(GenerarPlan(d), time.Date(2026, 10, 1, 9, 30, 0, 0, time.UTC))
	if !m.EnMora || m.Dias != 16 {
		t.Errorf("sin pagos al 1 de octubre: %+v", m)
	}
	// Con la primera cuota pagada, la siguiente vence el 15 de octubre: al día.
	d.Pagos = []PagoPlan{{Monto: 184598, Fecha: primera}}
	d.CapitalAbonado = 154598
	m = CalcularMora(GenerarPlan(d), time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC))
	if m.EnMora {
		t.Errorf("con la cuota al día no debe haber mora: %+v", m)
	}
	// El mismo día del vencimiento todavía no hay mora.
	m = CalcularMora(GenerarPlan(d), time.Date(2026, 10, 15, 23, 0, 0, 0, time.UTC))
	if m.EnMora {
		t.Errorf("el día del vencimiento no es mora: %+v", m)
	}
	m = CalcularMora(GenerarPlan(d), time.Date(2026, 10, 16, 0, 0, 0, 0, time.UTC))
	if !m.EnMora || m.Dias != 1 {
		t.Errorf("un día después del vencimiento: %+v", m)
	}
}

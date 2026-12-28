package services_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/judafago98/dato/internal/db"
	"github.com/judafago98/dato/internal/pruebas"
	"github.com/judafago98/dato/internal/security"
	"github.com/judafago98/dato/internal/services"
)

var actor = services.Actor{IDUsuario: 1, IP: "127.0.0.1"}

func caja(t *testing.T, s *services.Servicio) float64 {
	t.Helper()
	f, err := db.Una(context.Background(), s.DB.SQL, `SELECT saldo_actual FROM Bolsas_Capital ORDER BY id_bolsa ASC LIMIT 1`)
	if err != nil {
		t.Fatal(err)
	}
	return f.F("saldo_actual")
}

func estado(t *testing.T, err error) int {
	t.Helper()
	if e, ok := services.ComoNegocio(err); ok {
		return e.Estado
	}
	if err != nil {
		t.Fatalf("error inesperado: %v", err)
	}
	return 0
}

// sembrar crea un cliente y equipos (imei → costo) pagados con la caja general.
func sembrar(t *testing.T, s *services.Servicio, equipos map[string]float64) int64 {
	t.Helper()
	ctx := context.Background()
	id, err := s.CrearCliente(ctx, actor, &services.ClienteEntrada{Documento: fmt.Sprintf("9%d", len(equipos)*7919+int(s.Ahora().UnixNano()%100000)), Nombre: "Cliente Prueba"})
	if err != nil {
		t.Fatal(err)
	}
	for imei, costo := range equipos {
		cond := "Nuevo"
		if strings.HasPrefix(imei, "RET") {
			cond = "Retoma"
		}
		if _, err := s.IngresarEquipos(ctx, actor, &services.IngresoEntrada{Categoria: "Celular", Marca: "Marca", Modelo: "Modelo", Cantidad: 1, IMEI: imei, Condicion: cond, IDBolsa: 1, Costo: costo, PrecioVenta: costo + 500000}); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func ventaFinanciada(cliente int64, imei string) *services.VentaEntrada {
	return &services.VentaEntrada{Tipo: services.VentaFinanciado, IDCliente: cliente, IMEIs: []string{imei}, FechaVenta: "2026-06-01", FechaPrimeraCuota: "2026-07-01",
		Precio: 1300000, AbonoEfectivo: 300000, Plazo: 6, Tasa: 3, Comision: 50000, VendedorNuevo: "Vendedor Uno", IDCuenta: 1}
}

func TestMigracionEsIdempotente(t *testing.T) {
	s, _ := pruebas.Base(t)
	ctx := context.Background()
	informe, err := s.DB.Migrar(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range informe {
		if !strings.HasPrefix(l, "ya estaba") {
			t.Errorf("la segunda pasada no debía cambiar nada: %s", l)
		}
	}
	if n, _ := s.DB.MigracionesPendientes(ctx); n != 0 {
		t.Errorf("quedaron %d migraciones pendientes", n)
	}
}

func TestVentaPagoYAnulacionDejanLaCajaExacta(t *testing.T) {
	s, _ := pruebas.Base(t)
	ctx := context.Background()
	cliente := sembrar(t, s, map[string]float64{"A1": 800000})
	inicial := caja(t, s) // 50.000.000 - 800.000

	id, err := s.RegistrarVenta(ctx, actor, ventaFinanciada(cliente, "A1"))
	if err != nil {
		t.Fatal(err)
	}
	if got := caja(t, s); got != inicial+300000 {
		t.Fatalf("tras la venta la caja debía subir el abono: %v", got)
	}
	c, _ := s.CreditoPorID(ctx, id)
	if c.Cuota != 184598 || c.Saldo != 1000000 {
		t.Fatalf("cuota %v saldo %v", c.Cuota, c.Saldo)
	}

	// Comisión pagada: sale de la caja.
	pend, _ := s.ComisionesPendientes(ctx)
	if len(pend) != 1 {
		t.Fatalf("debía haber 1 comisión pendiente, hay %d", len(pend))
	}
	if err := s.PagarComision(ctx, actor, pend[0].I("id_gasto"), "2026-06-02"); err != nil {
		t.Fatal(err)
	}
	if err := s.PagarComision(ctx, actor, pend[0].I("id_gasto"), "2026-06-02"); estado(t, err) != 409 {
		t.Error("pagar dos veces la misma comisión debía rechazarse")
	}

	res, err := s.RegistrarPago(ctx, actor, &services.PagoEntrada{IDCredito: id, Monto: 184598, Fecha: "2026-07-01", IDCuenta: 1})
	if err != nil {
		t.Fatal(err)
	}
	if res.Interes != 30000 || res.Capital != 154598 || res.SaldoNuevo != 845402 {
		t.Fatalf("imputación inesperada: %+v", res)
	}
	if got := caja(t, s); got != inicial+300000-50000+184598 {
		t.Fatalf("caja tras el pago: %v", got)
	}

	if err := s.AnularPago(ctx, actor, res.IDPago, "prueba de anulación"); err != nil {
		t.Fatal(err)
	}
	if err := s.AnularPago(ctx, actor, res.IDPago, "prueba de anulación"); estado(t, err) != 409 {
		t.Error("anular dos veces el mismo pago debía rechazarse")
	}
	if got := caja(t, s); got != inicial+300000-50000 {
		t.Fatalf("caja tras anular el pago: %v", got)
	}

	if err := s.AnularVenta(ctx, actor, id, "prueba de anulación"); err != nil {
		t.Fatal(err)
	}
	if got := caja(t, s); got != inicial {
		t.Fatalf("tras anular la venta la caja debía volver a %v y quedó en %v", inicial, got)
	}
	eq, _ := db.Una(ctx, s.DB.SQL, `SELECT estado FROM Inventario WHERE imei = 'A1'`)
	if eq.S("estado") != "Disponible" {
		t.Errorf("el equipo debía volver a bodega: %s", eq.S("estado"))
	}
	n, _ := db.Una(ctx, s.DB.SQL, `SELECT (SELECT COUNT(*) FROM Creditos) AS c, (SELECT COUNT(*) FROM Pagos) AS p, (SELECT COUNT(*) FROM Creditos WHERE anulado = 1 AND motivo_anulacion <> '') AS a`)
	if n.I("c") != 1 || n.I("p") != 2 || n.I("a") != 1 {
		t.Errorf("la anulación no debe borrar nada: %v", n)
	}
	if c, _ := s.CreditoPorID(ctx, id); c != nil {
		t.Error("un crédito anulado no debe aparecer como vigente")
	}
	// El equipo se puede volver a vender.
	if _, err := s.RegistrarVenta(ctx, actor, ventaFinanciada(cliente, "A1")); err != nil {
		t.Errorf("el equipo recuperado debía poder venderse de nuevo: %v", err)
	}
}

func TestDosVentasSimultaneasDelMismoEquipo(t *testing.T) {
	s, _ := pruebas.Base(t)
	cliente := sembrar(t, s, map[string]float64{"B1": 800000})
	var wg sync.WaitGroup
	errs := make([]error, 6)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = s.RegistrarVenta(context.Background(), actor, ventaFinanciada(cliente, "B1"))
		}(i)
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
		} else if estado(t, err) != 409 {
			t.Errorf("se esperaba conflicto, llegó: %v", err)
		}
	}
	if ok != 1 {
		t.Fatalf("solo una venta debía quedar registrada, quedaron %d", ok)
	}
	if got := caja(t, s); got != 50000000-800000+300000 {
		t.Errorf("la caja solo debía recibir un abono: %v", got)
	}
}

func TestPagoNoSuperaElPazYSalvoNiSeDuplica(t *testing.T) {
	s, _ := pruebas.Base(t)
	ctx := context.Background()
	cliente := sembrar(t, s, map[string]float64{"C1": 800000})
	id, err := s.RegistrarVenta(ctx, actor, ventaFinanciada(cliente, "C1"))
	if err != nil {
		t.Fatal(err)
	}
	// Paz y salvo: 1.000.000 + 3% = 1.030.000
	if _, err := s.RegistrarPago(ctx, actor, &services.PagoEntrada{IDCredito: id, Monto: 1030001, Fecha: "2026-07-01", IDCuenta: 1}); estado(t, err) != 400 {
		t.Fatal("un pago mayor al paz y salvo debía rechazarse")
	}
	// Dos cajeros registran el paz y salvo al tiempo: solo uno debe entrar.
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = s.RegistrarPago(context.Background(), actor, &services.PagoEntrada{IDCredito: id, Monto: 1030000, Fecha: "2026-07-01", IDCuenta: 1})
		}(i)
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
		}
	}
	if ok != 1 {
		t.Fatalf("solo un paz y salvo debía registrarse, se registraron %d", ok)
	}
	f, _ := db.Una(ctx, s.DB.SQL, `SELECT estado FROM Creditos WHERE id_credito = ?`, id)
	if f.S("estado") != "Pagado" {
		t.Errorf("el crédito debía quedar Pagado: %s", f.S("estado"))
	}
}

func TestAbonoQueReduceLaCuotaYSuAnulacion(t *testing.T) {
	s, _ := pruebas.Base(t)
	ctx := context.Background()
	cliente := sembrar(t, s, map[string]float64{"D1": 800000})
	id, _ := s.RegistrarVenta(ctx, actor, ventaFinanciada(cliente, "D1"))
	res, err := s.RegistrarPago(ctx, actor, &services.PagoEntrada{IDCredito: id, Monto: 500000, Fecha: "2026-07-01", Tipo: services.PagoReduceCuota, IDCuenta: 1})
	if err != nil {
		t.Fatal(err)
	}
	if res.CuotaNueva != 115728 || res.CuotasRestantes != 5 || res.SaldoNuevo != 530000 {
		t.Fatalf("regla de reducir cuota: %+v", res)
	}
	if c, _ := s.CreditoPorID(ctx, id); c.Cuota != 115728 {
		t.Fatalf("la cuota no bajó: %v", c.Cuota)
	}
	if err := s.AnularPago(ctx, actor, res.IDPago, "abono equivocado"); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.CreditoPorID(ctx, id); c.Cuota != 184598 || c.Saldo != 1000000 {
		t.Fatalf("anular el abono debía devolver la cuota original: cuota %v saldo %v", c.Cuota, c.Saldo)
	}
	// Reducir el tiempo no cambia la cuota.
	res, err = s.RegistrarPago(ctx, actor, &services.PagoEntrada{IDCredito: id, Monto: 500000, Fecha: "2026-07-01", Tipo: services.PagoReduceTiempo, IDCuenta: 1})
	if err != nil {
		t.Fatal(err)
	}
	if res.CuotaNueva != 184598 || res.CuotasRestantes != 4 {
		t.Fatalf("reducir tiempo: %+v", res)
	}
}

func TestCreditoDelFondoExternoNoSumaALaCaja(t *testing.T) {
	s, _ := pruebas.Base(t)
	ctx := context.Background()
	cliente := sembrar(t, s, map[string]float64{"E1": 800000})
	inicial := caja(t, s)
	in := ventaFinanciada(cliente, "E1")
	in.Tipo, in.Comision, in.VendedorNuevo = services.VentaFondeo, 0, ""
	id, err := s.RegistrarVenta(ctx, actor, in)
	if err != nil {
		t.Fatal(err)
	}
	// El fondo paga hoy el valor completo.
	if got := caja(t, s); got != inicial+1300000 {
		t.Fatalf("caja tras vender la cartera: %v", got)
	}
	res, err := s.RegistrarPago(ctx, actor, &services.PagoEntrada{IDCredito: id, Monto: 184598, Fecha: "2026-07-01", IDCuenta: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := caja(t, s); got != inicial+1300000 {
		t.Fatalf("la cuota de un crédito del fondo no debe sumar a la caja: %v", got)
	}
	f, _ := s.ResumenFondo(ctx)
	if f.Pendiente != 184598 {
		t.Fatalf("por entregar al fondo: %v", f.Pendiente)
	}
	if _, err := s.RegistrarEntregaFondo(ctx, actor, 100000, "2026-07-02", ""); err != nil {
		t.Fatal(err)
	}
	if f, _ = s.ResumenFondo(ctx); f.Pendiente != 84598 {
		t.Fatalf("por entregar tras la entrega: %v", f.Pendiente)
	}
	// Anular esa cuota no saca de la caja dinero que nunca entró.
	if err := s.AnularPago(ctx, actor, res.IDPago, "prueba fondo"); err != nil {
		t.Fatal(err)
	}
	if got := caja(t, s); got != inicial+1300000 {
		t.Fatalf("caja tras anular la cuota del fondo: %v", got)
	}
	if err := s.AnularVenta(ctx, actor, id, "prueba fondo"); err != nil {
		t.Fatal(err)
	}
	if got := caja(t, s); got != inicial {
		t.Fatalf("caja tras anular la venta al fondo: %v, se esperaba %v", got, inicial)
	}
}

func TestCadaRetomaSirveParaUnaSolaVenta(t *testing.T) {
	s, _ := pruebas.Base(t)
	ctx := context.Background()
	cliente := sembrar(t, s, map[string]float64{"F1": 800000, "F2": 800000, "RET1": 200000})
	in := ventaFinanciada(cliente, "F1")
	in.IMEIRetoma = "RET1"
	if _, err := s.RegistrarVenta(ctx, actor, in); err != nil {
		t.Fatal(err)
	}
	in2 := ventaFinanciada(cliente, "F2")
	in2.IMEIRetoma = "RET1"
	if _, err := s.RegistrarVenta(ctx, actor, in2); estado(t, err) == 0 {
		t.Fatal("la misma retoma no debía servir para una segunda venta")
	}
}

func TestValidacionesDeVentaYSocio(t *testing.T) {
	s, _ := pruebas.Base(t)
	ctx := context.Background()
	cliente := sembrar(t, s, map[string]float64{"G1": 800000})
	in := ventaFinanciada(cliente, "G1")
	in.AbonoEfectivo = 2000000
	if _, err := s.RegistrarVenta(ctx, actor, in); estado(t, err) != 400 {
		t.Error("un abono mayor al precio debía rechazarse")
	}
	in = ventaFinanciada(cliente, "G1")
	in.Tasa = 9
	if _, err := s.RegistrarVenta(ctx, actor, in); estado(t, err) != 400 {
		t.Error("una tasa fuera de la lista debía rechazarse")
	}
	idDeuda, err := s.RegistrarFondeo(ctx, actor, &services.FondeoEntrada{Prestamista: "Socio", Invertido: 1000000, Retorno: 1200000, Fecha: "2026-06-01", IDCuenta: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PagarSocio(ctx, actor, &services.PagoSocioEntrada{IDDeuda: idDeuda, Capital: 1000000, Rendimiento: 300000, Fecha: "2026-06-02"}); estado(t, err) != 400 {
		t.Error("pagarle a un socio más de lo que se le debe debía rechazarse")
	}
	antes := caja(t, s)
	if err := s.PagarSocio(ctx, actor, &services.PagoSocioEntrada{IDDeuda: idDeuda, Capital: 1000000, Rendimiento: 200000, Fecha: "2026-06-02"}); err != nil {
		t.Fatal(err)
	}
	if got := caja(t, s); got != antes-1200000 {
		t.Errorf("caja tras pagar al socio: %v", got)
	}
}

func TestRetirarEquipoDevuelveElDineroYPermiteReingresarlo(t *testing.T) {
	s, _ := pruebas.Base(t)
	ctx := context.Background()
	sembrar(t, s, map[string]float64{"H1": 800000})
	if err := s.EliminarEquipo(ctx, actor, "H1", "ingresado por error"); err != nil {
		t.Fatal(err)
	}
	if got := caja(t, s); got != 50000000 {
		t.Fatalf("el costo debía volver al bolsillo: %v", got)
	}
	if b, _ := s.EquiposDisponibles(ctx); len(b.Equipos) != 0 {
		t.Error("el equipo retirado no debe verse en bodega")
	}
	if _, err := s.IngresarEquipos(ctx, actor, &services.IngresoEntrada{Categoria: "Celular", Marca: "M", Modelo: "X", Cantidad: 1, IMEI: "H1", Condicion: "Nuevo", IDBolsa: 1, Costo: 700000}); err != nil {
		t.Fatalf("un IMEI retirado debía poder ingresarse de nuevo: %v", err)
	}
	if _, err := s.IngresarEquipos(ctx, actor, &services.IngresoEntrada{Categoria: "Celular", Marca: "M", Modelo: "X", Cantidad: 1, IMEI: "H1", Condicion: "Nuevo", IDBolsa: 1, Costo: 700000}); estado(t, err) != 409 {
		t.Error("un IMEI repetido debía rechazarse")
	}
	if _, err := s.IngresarEquipos(ctx, actor, &services.IngresoEntrada{Categoria: "Celular", Marca: "M", Modelo: "X", Cantidad: 1, Condicion: "Nuevo", IDBolsa: 1, Costo: 990000000}); estado(t, err) != 409 {
		t.Error("comprar por encima del saldo del bolsillo debía rechazarse")
	}
}

func TestIngresoMigraLaClaveEnTextoPlano(t *testing.T) {
	s, _ := pruebas.Base(t)
	ctx := context.Background()
	if _, err := s.Autenticar(ctx, "admin", "incorrecta"); err != services.ErrCredenciales {
		t.Fatalf("clave mala: %v", err)
	}
	if _, err := s.Autenticar(ctx, "no-existe", "clave-vieja"); err != services.ErrCredenciales {
		t.Fatalf("usuario inexistente: %v", err)
	}
	u, err := s.Autenticar(ctx, "admin", "clave-vieja")
	if err != nil || !u.Admin {
		t.Fatalf("la clave heredada debía servir una vez: %v", err)
	}
	f, _ := db.Una(ctx, s.DB.SQL, `SELECT password_hash FROM Usuarios WHERE username = 'admin'`)
	if !security.EsHash(f.S("password_hash")) {
		t.Fatal("la clave debía quedar cifrada tras el primer ingreso")
	}
	if _, err := s.Autenticar(ctx, "admin", "clave-vieja"); err != nil {
		t.Fatalf("la misma clave debe seguir sirviendo ya cifrada: %v", err)
	}
	// Desactivar al vendedor le cierra la puerta; al único administrador no se le puede desactivar.
	if err := s.ActivarUsuario(ctx, actor, 2, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Autenticar(ctx, "vendedor", "otra-clave-vieja"); err != services.ErrCredenciales {
		t.Error("un usuario desactivado no debe poder entrar")
	}
	if err := s.CambiarRol(ctx, actor, 1, "Vendedor"); estado(t, err) != 409 {
		t.Error("no se debe poder dejar el sistema sin administrador")
	}
}

func TestPanelCuadraConLosBolsillos(t *testing.T) {
	s, cfg := pruebas.Base(t)
	ctx := context.Background()
	// Para que la fórmula del Panel y los bolsillos partan del mismo punto.
	cfg.CapitalInicial = 50000000
	cliente := sembrar(t, s, map[string]float64{"I1": 800000, "I2": 900000})
	id, _ := s.RegistrarVenta(ctx, actor, ventaFinanciada(cliente, "I1"))
	if _, err := s.RegistrarPago(ctx, actor, &services.PagoEntrada{IDCredito: id, Monto: 184598, Fecha: "2026-07-01", IDCuenta: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegistrarGasto(ctx, actor, &services.GastoEntrada{Tipo: services.TipoGastoOperativo, Descripcion: "Arriendo", Monto: 100000, Fecha: "2026-07-01"}); err != nil {
		t.Fatal(err)
	}
	pend, _ := s.ComisionesPendientes(ctx)
	if err := s.PagarComision(ctx, actor, pend[0].I("id_gasto"), "2026-07-01"); err != nil {
		t.Fatal(err)
	}
	p, err := s.PanelPrincipal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if p.Caja != caja(t, s) || p.Diferencia != 0 {
		t.Fatalf("la caja oficial (%v) debía coincidir con los bolsillos (%v)", p.Caja, p.SumaBolsillos)
	}
	if p.Bodega != 900000 || p.ComisionesPagas != 50000 || p.GastosFijos != 100000 {
		t.Errorf("cifras del panel: %+v", p)
	}
	// Una venta anulada no deja rastro en las cifras.
	antes := *p
	id2, _ := s.RegistrarVenta(ctx, actor, ventaFinanciada(cliente, "I2"))
	if err := s.AnularVenta(ctx, actor, id2, "prueba del panel"); err != nil {
		t.Fatal(err)
	}
	p, _ = s.PanelPrincipal(ctx)
	if p.Caja != antes.Caja || p.Patrimonio != antes.Patrimonio || p.Cartera != antes.Cartera {
		t.Errorf("una venta anulada cambió las cifras: caja %v→%v patrimonio %v→%v", antes.Caja, p.Caja, antes.Patrimonio, p.Patrimonio)
	}
}

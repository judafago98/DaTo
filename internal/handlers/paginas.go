package handlers

import (
	"context"
	"math"
	"net/http"
	"strconv"

	"github.com/judafago98/dato/internal/db"
	"github.com/judafago98/dato/internal/services"
)

// carga acumula el primer error de una serie de consultas, para no repetir
// la misma comprobación en cada controlador.
type carga struct {
	ctx context.Context
	err error
}

func tomar[T any](c *carga, fn func(context.Context) (T, error)) T {
	var cero T
	if c.err != nil {
		return cero
	}
	v, err := fn(c.ctx)
	if err != nil {
		c.err = err
		return cero
	}
	return v
}

func (a *App) pagina(w http.ResponseWriter, r *http.Request, c *carga, archivo, titulo, modulo string, datos map[string]any) {
	if c != nil && c.err != nil {
		a.fallar(w, r, c.err)
		return
	}
	v := a.vista(r, titulo, modulo)
	v.D = datos
	a.pintar(w, archivo, "base", v)
}

func anioDe(r *http.Request, porDefecto int) int {
	n, err := strconv.Atoi(r.URL.Query().Get("anio"))
	if err != nil || n < 2020 || n > porDefecto+1 {
		return porDefecto
	}
	return n
}

func anios(actual int) []int {
	var out []int
	for y := actual; y >= 2024 && len(out) < 6; y-- {
		out = append(out, y)
	}
	return out
}

func (a *App) verPanel(w http.ResponseWriter, r *http.Request, u *services.Usuario) {
	c := &carga{ctx: r.Context()}
	hoy := a.Svc.Hoy()
	anio := anioDe(r, hoy.Year())
	p := tomar(c, a.Svc.PanelPrincipal)
	recaudo := tomar(c, func(ctx context.Context) ([]services.PuntoSerie, error) { return a.Svc.RecaudoMensual(ctx, anio) })
	proy := tomar(c, func(ctx context.Context) ([]services.PuntoSerie, error) { return a.Svc.ProyeccionCobro(ctx, anio) })
	patr := tomar(c, a.Svc.PatrimonioMensual)
	a.pagina(w, r, c, "panel.html", "Panel principal", "inicio", map[string]any{
		"P": p, "Anio": anio, "Anios": anios(hoy.Year()),
		"Series": map[string]any{"recaudo": recaudo, "proyeccion": proy, "patrimonio": patr},
	})
}

func (a *App) verSimulador(w http.ResponseWriter, r *http.Request, u *services.Usuario) {
	c := &carga{ctx: r.Context()}
	creditos := tomar(c, a.Svc.CreditosActivos)
	a.pagina(w, r, c, "simulador.html", "Cotizador y simulación", "simulador", map[string]any{"Tasas": a.Cfg.TasasPermitidas, "Creditos": creditos})
}

func (a *App) apiSimular(w http.ResponseWriter, r *http.Request, u *services.Usuario) {
	var in struct {
		Precio float64 `json:"precio"`
		Abono  float64 `json:"abono"`
		Plazo  int     `json:"plazo"`
		Tasa   float64 `json:"tasa"`
	}
	if err := leerJSON(r, &in); err != nil {
		a.fallar(w, r, err)
		return
	}
	if in.Plazo < 1 || in.Plazo > 72 || in.Precio < 0 || in.Abono < 0 || !a.Cfg.TasaPermitida(in.Tasa) {
		a.fallar(w, r, &services.ErrNegocio{Estado: http.StatusBadRequest, Msg: "Revisa el valor, el plazo (1 a 72 meses) y la tasa."})
		return
	}
	capital := in.Precio - in.Abono
	res := map[string]any{"capital": capital, "cubre": capital <= 0 && in.Precio > 0}
	if capital > 0 {
		cuota := services.CuotaFija(capital, in.Tasa, in.Plazo)
		total := float64(cuota) * float64(in.Plazo)
		res["cuota"] = cuota
		res["cuota_texto"] = services.FmtCOP(float64(cuota))
		res["capital_texto"] = services.FmtCOP(capital)
		res["total_texto"] = services.FmtCOP(total)
		res["interes_texto"] = services.FmtCOP(total - capital)
	}
	a.responder(w, res)
}

// apiCredito devuelve el estado de un crédito para la caja, el simulador de
// paz y salvo y las notificaciones.
func (a *App) apiCredito(w http.ResponseWriter, r *http.Request, u *services.Usuario) {
	if !(u.Puede("pagos") || u.Puede("simulador") || u.Puede("notificar") || u.Puede("vencimientos")) {
		a.errorPagina(w, r, http.StatusForbidden, "No tienes permiso para consultar créditos.")
		return
	}
	c, err := a.Svc.CreditoPorID(r.Context(), idDeRuta(r, "id"))
	if err != nil {
		a.fallar(w, r, err)
		return
	}
	if c == nil {
		a.errorPagina(w, r, http.StatusNotFound, "El crédito no existe.")
		return
	}
	llave, err := a.Svc.LlaveDePago(r.Context())
	if err != nil {
		a.fallar(w, r, err)
		return
	}
	res := map[string]any{
		"id": c.ID, "cliente": c.Cliente, "documento": c.Documento, "equipos": c.Equipos, "estado": c.Estado,
		"fondo_externo": c.EsFondoExterno(),
		"saldo":         c.Saldo, "saldo_texto": services.FmtCOP(c.Saldo),
		"interes_mes_texto": services.FmtCOP(c.InteresMes),
		"paz_y_salvo":       c.PazYSalvo, "paz_y_salvo_texto": services.FmtCOP(c.PazYSalvo),
		"maximo": math.Ceil(c.PazYSalvo),
		"cuota":  c.Cuota, "cuota_texto": services.FmtCOP(c.Cuota),
		"cuota_visual": c.CuotaVisual, "cuota_visual_texto": services.FmtCOP(c.CuotaVisual),
		"cuotas_restantes": c.CuotasRestantes, "cuotas_pagadas": c.CuotasPagadas,
		"dia_pago": c.DiaDePago(), "plan": c.Plan,
		"en_mora": c.Mora.EnMora, "dias_mora": c.Mora.Dias,
		"notificado": c.Notificado, "mensaje": a.Svc.MensajeWhatsApp(c, llave),
	}
	if c.Notificado {
		res["notificado_por"] = c.UsuarioNotifica
		res["notificado_fecha"] = aFecha(c.FechaNotificacion)
		res["notificado_nota"] = c.NotaNotificacion
	}
	if c.UltimoPago != nil {
		res["ultimo_pago_texto"] = services.FmtCOP(c.UltimoPago.Monto) + " el " + c.UltimoPago.Fecha.Format("2006-01-02")
	}
	a.responder(w, res)
}

func (a *App) verInventario(w http.ResponseWriter, r *http.Request, u *services.Usuario) {
	c := &carga{ctx: r.Context()}
	a.pagina(w, r, c, "inventario.html", "Inventario", "inventario", map[string]any{
		"Bodega":      tomar(c, a.Svc.EquiposDisponibles),
		"Historial":   tomar(c, a.Svc.HistorialInventario),
		"Analitica":   tomar(c, a.Svc.AnaliticaInventario),
		"Bolsillos":   tomar(c, a.Svc.Bolsillos),
		"Sugerencias": tomar(c, a.Svc.SugerenciasInventario),
		"Categorias":  services.CategoriasInventario,
		"Condiciones": services.CondicionesEquipo,
		"Capacidades": map[string][]string{"moviles": services.CapacidadesMoviles, "pc": services.CapacidadesPC, "electro": services.CapacidadesElectro},
	})
}

func (a *App) verClientes(w http.ResponseWriter, r *http.Request, u *services.Usuario) {
	c := &carga{ctx: r.Context()}
	a.pagina(w, r, c, "clientes.html", "Clientes", "clientes", map[string]any{
		"Clientes": tomar(c, a.Svc.Clientes), "Ciudades": services.CiudadesColombia,
	})
}

func (a *App) verCliente(w http.ResponseWriter, r *http.Request, u *services.Usuario) {
	ctx := r.Context()
	id := idDeRuta(r, "id")
	cli, err := a.Svc.ClientePorID(ctx, id)
	if err != nil {
		a.fallar(w, r, err)
		return
	}
	if cli == nil {
		a.errorPagina(w, r, http.StatusNotFound, "El cliente no existe.")
		return
	}
	c := &carga{ctx: ctx}
	historial := tomar(c, func(ctx context.Context) ([]db.Fila, error) { return a.Svc.HistorialCliente(ctx, id) })
	creditos := tomar(c, func(ctx context.Context) ([]*services.Credito, error) { return a.Svc.CreditosActivosDeCliente(ctx, id) })
	// LTV: lo pagado por el cliente, sin los cruces de retoma (misma regla del directorio).
	var ltv float64
	for _, p := range historial {
		if m := p.S("motivo_ingreso"); m != services.MotivoRetoma && m != services.MotivoRetomaLegado {
			ltv += p.F("monto_recibido")
		}
	}
	a.pagina(w, r, c, "cliente.html", cli.S("nombre_completo"), "clientes", map[string]any{
		"Cliente": cli, "Pagos": historial, "Creditos": creditos, "LTV": ltv, "Ciudades": services.CiudadesColombia,
	})
}

func (a *App) verVentas(w http.ResponseWriter, r *http.Request, u *services.Usuario) {
	c := &carga{ctx: r.Context()}
	a.pagina(w, r, c, "ventas.html", "Registro de ventas", "ventas", map[string]any{
		"Op": tomar(c, a.Svc.OpcionesDeVenta), "Tasas": a.Cfg.TasasPermitidas,
	})
}

func (a *App) verCaja(w http.ResponseWriter, r *http.Request, u *services.Usuario) {
	c := &carga{ctx: r.Context()}
	a.pagina(w, r, c, "caja.html", "Caja y recaudos", "pagos", map[string]any{
		"Creditos": tomar(c, a.Svc.CreditosActivos), "Cuentas": tomar(c, a.Svc.Cuentas),
		"Preseleccion": r.URL.Query().Get("credito"),
	})
}

func (a *App) verCartera(w http.ResponseWriter, r *http.Request, u *services.Usuario) {
	todos, mora, err := a.Svc.Cartera(r.Context())
	if err != nil {
		a.fallar(w, r, err)
		return
	}
	var saldo float64
	for _, c := range todos {
		saldo += c.Saldo
	}
	a.pagina(w, r, nil, "cartera.html", "Cartera y vencimientos", "vencimientos", map[string]any{"Todos": todos, "Mora": mora, "Saldo": saldo})
}

func (a *App) verNotificaciones(w http.ResponseWriter, r *http.Request, u *services.Usuario) {
	c := &carga{ctx: r.Context()}
	a.pagina(w, r, c, "notificaciones.html", "Notificaciones a clientes", "notificar", map[string]any{
		"Creditos": tomar(c, a.Svc.CreditosActivos), "Llave": tomar(c, a.Svc.LlaveDePago),
	})
}

func (a *App) verHistorial(w http.ResponseWriter, r *http.Request, u *services.Usuario) {
	c := &carga{ctx: r.Context()}
	a.pagina(w, r, c, "historial.html", "Historial y anulaciones", "historial", map[string]any{
		"Contratos":   tomar(c, a.Svc.Contratos),
		"Pagos":       tomar(c, func(ctx context.Context) (any, error) { return a.Svc.PagosRecientes(ctx, 100) }),
		"Ventas":      tomar(c, a.Svc.VentasAnulables),
		"Bodega":      tomar(c, a.Svc.EquiposDisponibles),
		"Anulaciones": tomar(c, a.Svc.Anulaciones),
		"Auditoria":   tomar(c, func(ctx context.Context) (any, error) { return a.Svc.Auditoria(ctx, 300) }),
	})
}

func (a *App) verEgresos(w http.ResponseWriter, r *http.Request, u *services.Usuario) {
	c := &carga{ctx: r.Context()}
	a.pagina(w, r, c, "egresos.html", "Egresos", "egresos", map[string]any{
		"Pendientes": tomar(c, a.Svc.ComisionesPendientes), "Comisiones": tomar(c, a.Svc.HistorialComisiones),
		"Gastos": tomar(c, a.Svc.HistorialGastos), "Proveedor": tomar(c, a.Svc.GastosProveedorAntiguos),
		"Tipos": services.TiposDeSalida,
	})
}

func (a *App) verSocios(w http.ResponseWriter, r *http.Request, u *services.Usuario) {
	c := &carga{ctx: r.Context()}
	a.pagina(w, r, c, "socios.html", "Socios y fondo externo", "flujo", map[string]any{
		"Socios": tomar(c, a.Svc.Socios), "Fondo": tomar(c, a.Svc.FondoExterno), "Cuentas": tomar(c, a.Svc.Cuentas),
	})
}

func (a *App) verReportes(w http.ResponseWriter, r *http.Request, u *services.Usuario) {
	c := &carga{ctx: r.Context()}
	hoy := a.Svc.Hoy()
	anio := anioDe(r, hoy.Year())
	dian := tomar(c, func(ctx context.Context) (any, error) { return a.Svc.RadarDIAN(ctx, anio) })
	a.pagina(w, r, c, "reportes.html", "Reportes", "reportes", map[string]any{
		"B": tomar(c, a.Svc.BalanceGeneral), "P": tomar(c, a.Svc.PanelPrincipal), "DIAN": dian,
		"ROI": tomar(c, a.Svc.ROIPorInversor), "Libro": tomar(c, a.Svc.LibroDiario),
		"Anio": anio, "Anios": anios(hoy.Year()),
	})
}

func (a *App) verConfiguracion(w http.ResponseWriter, r *http.Request, u *services.Usuario) {
	c := &carga{ctx: r.Context()}
	roles := tomar(c, a.Svc.Roles)
	permisos := map[string][]services.PermisoModulo{}
	for _, rol := range roles {
		nombre := rol.S("nombre_rol")
		permisos[nombre] = tomar(c, func(ctx context.Context) ([]services.PermisoModulo, error) { return a.Svc.PermisosDeRol(ctx, nombre) })
	}
	a.pagina(w, r, c, "configuracion.html", "Usuarios y configuración", "config_roles", map[string]any{
		"Usuarios": tomar(c, a.Svc.Usuarios), "Roles": roles, "Permisos": permisos, "Llave": tomar(c, a.Svc.LlaveDePago),
	})
}

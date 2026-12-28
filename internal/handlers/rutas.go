package handlers

import (
	"context"
	"io/fs"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/judafago98/dato/internal/security"
	"github.com/judafago98/dato/internal/services"
)

// Rutas arma el enrutador completo.
func (a *App) Rutas() http.Handler {
	m := http.NewServeMux()

	estaticos, _ := fs.Sub(a.archivos, "static")
	servidor := http.StripPrefix("/static/", http.FileServerFS(estaticos))
	m.HandleFunc("GET /static/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		if a.enVivo {
			w.Header().Set("Cache-Control", "no-cache")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=604800")
		}
		servidor.ServeHTTP(w, r)
	})
	m.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, estaticos, "img/favicon.ico")
	})
	m.HandleFunc("GET /salud", func(w http.ResponseWriter, r *http.Request) {
		if err := a.Svc.DB.SQL.PingContext(r.Context()); err != nil {
			escribirJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false})
			return
		}
		escribirJSON(w, http.StatusOK, map[string]any{"ok": true})
	})

	// Público
	m.HandleFunc("GET /{$}", a.inicio)
	m.HandleFunc("GET /ingresar", a.verIngreso)
	m.HandleFunc("POST /ingresar", a.ingresar)
	m.HandleFunc("POST /portal/ingresar", a.ingresarPortal)
	m.HandleFunc("POST /salir", a.salir)
	m.HandleFunc("GET /portal", a.portal)

	// Interno: páginas
	m.HandleFunc("GET /panel", a.interno("", a.verPanel))
	m.HandleFunc("GET /simulador", a.interno("simulador", a.verSimulador))
	m.HandleFunc("GET /inventario", a.interno("inventario", a.verInventario))
	m.HandleFunc("GET /clientes", a.interno("clientes", a.verClientes))
	m.HandleFunc("GET /clientes/{id}", a.interno("clientes", a.verCliente))
	m.HandleFunc("GET /ventas", a.interno("ventas", a.verVentas))
	m.HandleFunc("GET /caja", a.interno("pagos", a.verCaja))
	m.HandleFunc("GET /cartera", a.interno("vencimientos", a.verCartera))
	m.HandleFunc("GET /notificaciones", a.interno("notificar", a.verNotificaciones))
	m.HandleFunc("GET /historial", a.interno("historial", a.verHistorial))
	m.HandleFunc("GET /egresos", a.interno("egresos", a.verEgresos))
	m.HandleFunc("GET /socios", a.interno("flujo", a.verSocios))
	m.HandleFunc("GET /reportes", a.interno("reportes", a.verReportes))
	m.HandleFunc("GET /configuracion", a.interno("config_roles", a.verConfiguracion))

	// Interno: operaciones (JSON)
	m.HandleFunc("GET /api/creditos/{id}", a.interno("", a.apiCredito))
	m.HandleFunc("POST /api/simular", a.interno("simulador", a.apiSimular))
	m.HandleFunc("POST /api/inventario", a.interno("inventario", accion(a, func(ctx context.Context, act services.Actor, in *services.IngresoEntrada) (any, error) {
		imeis, err := a.Svc.IngresarEquipos(ctx, act, in)
		return map[string]any{"imeis": imeis, "mensaje": "Equipos agregados con éxito."}, err
	})))
	m.HandleFunc("POST /api/clientes", a.interno("clientes", accion(a, func(ctx context.Context, act services.Actor, in *services.ClienteEntrada) (any, error) {
		id, err := a.Svc.CrearCliente(ctx, act, in)
		return map[string]any{"id": id, "mensaje": "Cliente guardado exitosamente."}, err
	})))
	m.HandleFunc("POST /api/clientes/{id}", a.interno("clientes", func(w http.ResponseWriter, r *http.Request, u *services.Usuario) {
		var in services.ClienteEntrada
		if err := leerJSON(r, &in); err != nil {
			a.fallar(w, r, err)
			return
		}
		if err := a.Svc.EditarCliente(r.Context(), a.actor(r), idDeRuta(r, "id"), &in); err != nil {
			a.fallar(w, r, err)
			return
		}
		a.responder(w, map[string]any{"mensaje": "Datos actualizados."})
	}))
	m.HandleFunc("POST /api/ventas/cotizar", a.interno("ventas", accion(a, func(ctx context.Context, act services.Actor, in *services.VentaEntrada) (any, error) {
		return a.Svc.CotizarVenta(ctx, in)
	})))
	m.HandleFunc("POST /api/ventas", a.interno("ventas", accion(a, func(ctx context.Context, act services.Actor, in *services.VentaEntrada) (any, error) {
		id, err := a.Svc.RegistrarVenta(ctx, act, in)
		return map[string]any{"id_credito": id, "mensaje": "Venta registrada. Crédito #" + strconv.FormatInt(id, 10) + "."}, err
	})))
	m.HandleFunc("POST /api/pagos", a.interno("pagos", accion(a, func(ctx context.Context, act services.Actor, in *services.PagoEntrada) (any, error) {
		return a.Svc.RegistrarPago(ctx, act, in)
	})))
	m.HandleFunc("POST /api/notificaciones", a.interno("notificar", accion(a, func(ctx context.Context, act services.Actor, in *struct {
		IDCredito int64  `json:"id_credito"`
		Fecha     string `json:"fecha"`
		Nota      string `json:"nota"`
	}) (any, error) {
		return msg("Cliente marcado como notificado."), a.Svc.MarcarNotificado(ctx, act, in.IDCredito, in.Fecha, in.Nota)
	})))

	// Historial y anulaciones
	type anulacion struct {
		ID     int64  `json:"id"`
		IMEI   string `json:"imei"`
		Motivo string `json:"motivo"`
	}
	m.HandleFunc("POST /api/anular/pago", a.interno("historial", accion(a, func(ctx context.Context, act services.Actor, in *anulacion) (any, error) {
		return msg("Pago anulado y dinero retirado de la caja."), a.Svc.AnularPago(ctx, act, in.ID, in.Motivo)
	})))
	m.HandleFunc("POST /api/anular/venta", a.interno("historial", accion(a, func(ctx context.Context, act services.Actor, in *anulacion) (any, error) {
		return msg("Venta anulada. Los equipos volvieron a bodega."), a.Svc.AnularVenta(ctx, act, in.ID, in.Motivo)
	})))
	m.HandleFunc("POST /api/anular/equipo", a.interno("historial", accion(a, func(ctx context.Context, act services.Actor, in *anulacion) (any, error) {
		return msg("Equipo retirado de bodega y dinero devuelto a su bolsillo."), a.Svc.EliminarEquipo(ctx, act, in.IMEI, in.Motivo)
	})))

	// Egresos
	m.HandleFunc("POST /api/egresos/comision", a.interno("egresos", accion(a, func(ctx context.Context, act services.Actor, in *struct {
		ID    int64  `json:"id"`
		Fecha string `json:"fecha"`
	}) (any, error) {
		return msg("Comisión liquidada."), a.Svc.PagarComision(ctx, act, in.ID, in.Fecha)
	})))
	m.HandleFunc("POST /api/egresos/gasto", a.interno("egresos", accion(a, func(ctx context.Context, act services.Actor, in *services.GastoEntrada) (any, error) {
		_, err := a.Svc.RegistrarGasto(ctx, act, in)
		return msg("Salida de dinero registrada."), err
	})))
	m.HandleFunc("POST /api/egresos/anular", a.interno("egresos", accion(a, func(ctx context.Context, act services.Actor, in *anulacion) (any, error) {
		return msg("Salida anulada. El dinero volvió a la caja."), a.Svc.AnularGasto(ctx, act, in.ID)
	})))

	// Socios y fondo externo
	m.HandleFunc("POST /api/socios/fondeo", a.interno("flujo", accion(a, func(ctx context.Context, act services.Actor, in *services.FondeoEntrada) (any, error) {
		_, err := a.Svc.RegistrarFondeo(ctx, act, in)
		return msg("Inversión guardada y bolsillo creado."), err
	})))
	m.HandleFunc("POST /api/socios/pago", a.interno("flujo", accion(a, func(ctx context.Context, act services.Actor, in *services.PagoSocioEntrada) (any, error) {
		return msg("Pago al socio registrado."), a.Svc.PagarSocio(ctx, act, in)
	})))
	m.HandleFunc("POST /api/fondo/entrega", a.interno("flujo", accion(a, func(ctx context.Context, act services.Actor, in *struct {
		Monto float64 `json:"monto"`
		Fecha string  `json:"fecha"`
		Nota  string  `json:"nota"`
	}) (any, error) {
		_, err := a.Svc.RegistrarEntregaFondo(ctx, act, in.Monto, in.Fecha, in.Nota)
		return msg("Entrega al fondo registrada."), err
	})))
	m.HandleFunc("POST /api/fondo/entrega/anular", a.interno("flujo", accion(a, func(ctx context.Context, act services.Actor, in *anulacion) (any, error) {
		return msg("Entrega anulada."), a.Svc.AnularEntregaFondo(ctx, act, in.ID)
	})))

	// Usuarios y configuración
	type datosUsuario struct {
		ID      int64   `json:"id"`
		Usuario string  `json:"usuario"`
		Clave   string  `json:"clave"`
		Nombre  string  `json:"nombre"`
		Rol     string  `json:"rol"`
		Activo  bool    `json:"activo"`
		Modulos []int64 `json:"modulos"`
		Llave   string  `json:"llave"`
		Titular string  `json:"titular"`
		Nota    string  `json:"nota"`
	}
	conf := func(ruta string, fn func(ctx context.Context, act services.Actor, in *datosUsuario) (any, error)) {
		m.HandleFunc("POST "+ruta, a.interno("config_roles", accion(a, fn)))
	}
	conf("/api/usuarios", func(ctx context.Context, act services.Actor, in *datosUsuario) (any, error) {
		return msg("Empleado guardado."), a.Svc.CrearUsuario(ctx, act, in.Usuario, in.Clave, in.Nombre, in.Rol)
	})
	conf("/api/usuarios/rol", func(ctx context.Context, act services.Actor, in *datosUsuario) (any, error) {
		return msg("Cargo cambiado."), a.Svc.CambiarRol(ctx, act, in.ID, in.Rol)
	})
	conf("/api/usuarios/clave", func(ctx context.Context, act services.Actor, in *datosUsuario) (any, error) {
		return msg("Contraseña actualizada."), a.Svc.CambiarClave(ctx, act, in.ID, in.Clave)
	})
	conf("/api/usuarios/activo", func(ctx context.Context, act services.Actor, in *datosUsuario) (any, error) {
		return msg("Usuario actualizado."), a.Svc.ActivarUsuario(ctx, act, in.ID, in.Activo)
	})
	conf("/api/roles", func(ctx context.Context, act services.Actor, in *datosUsuario) (any, error) {
		return msg("Cargo creado."), a.Svc.CrearRol(ctx, act, in.Nombre)
	})
	conf("/api/permisos", func(ctx context.Context, act services.Actor, in *datosUsuario) (any, error) {
		return msg("Permisos guardados."), a.Svc.GuardarPermisos(ctx, act, in.Rol, in.Modulos)
	})
	conf("/api/llave", func(ctx context.Context, act services.Actor, in *datosUsuario) (any, error) {
		return msg("Llave de pago actualizada. Los clientes ya la ven en su portal."), a.Svc.GuardarLlaveDePago(ctx, act, in.Llave, in.Titular, in.Nota)
	})

	// Cualquier otra ruta
	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		a.errorPagina(w, r, http.StatusNotFound, "La página que buscas no existe.")
	})
	return a.base(m)
}

func msg(texto string) map[string]any { return map[string]any{"mensaje": texto} }

// accion convierte una operación de negocio en un controlador JSON: lee el
// cuerpo, ejecuta y responde con el sobre {ok, data} o {ok:false, error}.
func accion[T any](a *App, fn func(ctx context.Context, act services.Actor, in *T) (any, error)) manejadorInterno {
	return func(w http.ResponseWriter, r *http.Request, u *services.Usuario) {
		var in T
		if err := leerJSON(r, &in); err != nil {
			a.fallar(w, r, err)
			return
		}
		res, err := fn(r.Context(), a.actor(r), &in)
		if err != nil {
			a.fallar(w, r, err)
			return
		}
		a.responder(w, res)
	}
}

// ---------------------------------------------------------------------------
// Ingreso, salida y portal de clientes
// ---------------------------------------------------------------------------

func (a *App) inicio(w http.ResponseWriter, r *http.Request) {
	destino := "/ingresar"
	if s := a.Ses.Leer(r); s != nil {
		switch s.Tipo {
		case security.TipoUsuario:
			destino = "/panel"
		case security.TipoCliente:
			destino = "/portal"
		}
	}
	http.Redirect(w, r, destino, http.StatusSeeOther)
}

func (a *App) pintarIngreso(w http.ResponseWriter, r *http.Request, estado int, pestana, errorMsg string) {
	s := a.Ses.Anonima(w, r)
	v := a.vista(r, "Ingresar", "")
	v.CSRF = a.Ses.TokenCSRF(s)
	v.D = map[string]any{"Pestana": pestana, "Error": errorMsg}
	w.WriteHeader(estado)
	a.pintar(w, "ingresar.html", "publico", v)
}

func (a *App) verIngreso(w http.ResponseWriter, r *http.Request) {
	if s := a.Ses.Leer(r); s != nil && s.Tipo != security.TipoAnonimo {
		a.inicio(w, r)
		return
	}
	pestana := "cliente"
	if r.URL.Query().Get("equipo") != "" {
		pestana = "equipo"
	}
	a.pintarIngreso(w, r, http.StatusOK, pestana, "")
}

func minutos(d interface{ Minutes() float64 }) int {
	return int(math.Ceil(d.Minutes()))
}

func (a *App) ingresar(w http.ResponseWriter, r *http.Request) {
	s := a.Ses.Leer(r)
	if !a.Ses.CSRFValido(r, s) {
		a.pintarIngreso(w, r, http.StatusForbidden, "equipo", "La página estuvo abierta mucho tiempo. Intenta de nuevo.")
		return
	}
	ip := security.IPCliente(r, a.Cfg.TrustedProxy)
	usuario := strings.TrimSpace(r.PostFormValue("usuario"))
	clave := "login:" + ip + "|" + strings.ToLower(usuario)
	if ok, espera := a.limLogin.Permitir(clave); !ok {
		a.pintarIngreso(w, r, http.StatusTooManyRequests, "equipo", "Demasiados intentos. Espera "+strconv.Itoa(minutos(espera))+" minutos y vuelve a intentar.")
		return
	}
	u, err := a.Svc.Autenticar(r.Context(), usuario, r.PostFormValue("clave"))
	if err != nil {
		if err != services.ErrCredenciales {
			a.fallar(w, r, err)
			return
		}
		_ = a.Svc.Auditar(r.Context(), services.Actor{IP: ip}, "INGRESO FALLIDO", "Intento de ingreso con el usuario "+usuario)
		a.pintarIngreso(w, r, http.StatusUnauthorized, "equipo", "Usuario o contraseña incorrectos. Verifica tus credenciales.")
		return
	}
	a.limLogin.Olvidar(clave)
	a.Ses.Escribir(w, a.Ses.Nueva(security.TipoUsuario, u.ID, a.Cfg.SessionTTL))
	_ = a.Svc.Auditar(r.Context(), services.Actor{IDUsuario: u.ID, IP: ip}, "INGRESO", "Inició sesión")
	http.Redirect(w, r, "/panel", http.StatusSeeOther)
}

func (a *App) ingresarPortal(w http.ResponseWriter, r *http.Request) {
	s := a.Ses.Leer(r)
	if !a.Ses.CSRFValido(r, s) {
		a.pintarIngreso(w, r, http.StatusForbidden, "cliente", "La página estuvo abierta mucho tiempo. Intenta de nuevo.")
		return
	}
	ip := security.IPCliente(r, a.Cfg.TrustedProxy)
	if ok, espera := a.limPortal.Permitir("portal:" + ip); !ok {
		a.pintarIngreso(w, r, http.StatusTooManyRequests, "cliente", "Demasiadas consultas seguidas. Espera "+strconv.Itoa(minutos(espera))+" minutos y vuelve a intentar.")
		return
	}
	cli, err := a.Svc.ClientePorDocumento(r.Context(), r.PostFormValue("documento"))
	if err != nil {
		a.fallar(w, r, err)
		return
	}
	if cli == nil {
		// El mensaje no confirma si la cédula existe o no (decisión 6).
		a.pintarIngreso(w, r, http.StatusUnauthorized, "cliente", "No pudimos mostrar información con ese número. Revisa que esté bien escrito o escríbenos por WhatsApp.")
		return
	}
	a.Ses.Escribir(w, a.Ses.Nueva(security.TipoCliente, cli.I("id_cliente"), a.Cfg.PortalTTL))
	http.Redirect(w, r, "/portal", http.StatusSeeOther)
}

func (a *App) salir(w http.ResponseWriter, r *http.Request) {
	s := a.Ses.Leer(r)
	if s != nil && !a.Ses.CSRFValido(r, s) {
		a.errorPagina(w, r, http.StatusForbidden, "La página estuvo abierta mucho tiempo. Recárgala e intenta de nuevo.")
		return
	}
	a.Ses.Cerrar(w)
	http.Redirect(w, r, "/ingresar", http.StatusSeeOther)
}

func (a *App) portal(w http.ResponseWriter, r *http.Request) {
	s := a.Ses.Leer(r)
	if s == nil || s.Tipo != security.TipoCliente {
		http.Redirect(w, r, "/ingresar", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	cli, err := a.Svc.ClientePorID(ctx, s.ID)
	if err != nil {
		a.fallar(w, r, err)
		return
	}
	if cli == nil {
		a.Ses.Cerrar(w)
		http.Redirect(w, r, "/ingresar", http.StatusSeeOther)
		return
	}
	// Solo se consultan los créditos de este cliente: el id viene de la sesión firmada.
	creditos, err := a.Svc.CreditosActivosDeCliente(ctx, s.ID)
	if err != nil {
		a.fallar(w, r, err)
		return
	}
	llave, err := a.Svc.LlaveDePago(ctx)
	if err != nil {
		a.fallar(w, r, err)
		return
	}
	v := a.vista(r, "Mi estado de cuenta", "")
	v.CSRF = a.Ses.TokenCSRF(s)
	v.D = map[string]any{"Cliente": cli, "Creditos": creditos, "Llave": llave}
	if len(creditos) > 0 {
		elegido := creditos[0]
		if id, _ := strconv.ParseInt(r.URL.Query().Get("credito"), 10, 64); id > 0 {
			for _, c := range creditos {
				if c.ID == id {
					elegido = c
				}
			}
		}
		v.D["Credito"] = elegido
	}
	a.pintar(w, "portal.html", "publico", v)
}

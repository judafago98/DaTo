package services

import (
	"context"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/judafago98/dato/internal/db"
)

// Pago es un movimiento de la tabla Pagos.
type Pago struct {
	ID        int64
	IDCredito int64
	Monto     float64
	Tipo      string
	Capital   float64
	Interes   float64
	Fecha     time.Time
	Motivo    string
	Cuenta    string
	Cajero    string
}

// EsCuota indica si el movimiento cuenta como pago de cuota.
func (p Pago) EsCuota() bool {
	switch p.Motivo {
	case MotivoRetoma, MotivoAbonoInicial, MotivoRetomaLegado, MotivoContado, MotivoVentaCartera:
		return false
	}
	return true
}

// abonaCapital indica si el movimiento entra en la suma de capital abonado.
func (p Pago) abonaCapital() bool {
	switch p.Motivo {
	case MotivoRetoma, MotivoAbonoInicial, MotivoRetomaLegado, MotivoVentaCartera:
		return false
	}
	return true
}

// Credito reúne un crédito con todo lo que las pantallas necesitan calcular
// sobre él: saldo, paz y salvo, plan de pagos, cuotas restantes y mora.
type Credito struct {
	ID            int64
	IDCliente     int64
	Documento     string
	Cliente       string
	Telefono      string
	Equipos       string
	Estado        string
	Propietario   string
	PrecioVenta   float64
	AbonoInicial  float64
	Financiado    float64
	Tasa          float64 // fracción mensual
	Plazo         int
	Cuota         float64
	CuotaOriginal float64
	FechaInicio   time.Time
	PrimeraCuota  time.Time
	Comision      float64

	Notificado        bool
	FechaNotificacion time.Time
	NotaNotificacion  string
	UsuarioNotifica   string

	Pagos []Pago // todos los movimientos vigentes, del más reciente al más antiguo

	Saldo           float64 // deuda de capital
	InteresMes      float64
	PazYSalvo       float64
	CuotasRestantes int
	CuotaVisual     float64 // min(cuota, paz y salvo)
	UltimaCuota     bool
	Plan            []FilaPlan
	CuotasPagadas   int
	PlazoProyectado int
	UltimoPago      *Pago // último pago de cuota
	Mora            Mora
}

// EsFondoExterno indica si la cartera se vendió a un fondo.
func (c *Credito) EsFondoExterno() bool { return c.Propietario == PropietarioFondo }

// DiaDePago es el día del mes en que vence la cuota.
func (c *Credito) DiaDePago() int {
	if c.PrimeraCuota.IsZero() {
		return 0
	}
	return c.PrimeraCuota.Day()
}

// PagosDeCuota devuelve solo los pagos de cuotas, en orden de fecha.
func (c *Credito) pagosDeCuotaAsc() []PagoPlan {
	var out []PagoPlan
	for i := len(c.Pagos) - 1; i >= 0; i-- {
		if p := c.Pagos[i]; p.EsCuota() {
			out = append(out, PagoPlan{Monto: p.Monto, Fecha: p.Fecha})
		}
	}
	return out
}

// PagosVisiblesCliente son los movimientos que ve el cliente en su portal:
// todos menos el desembolso del fondo externo.
func (c *Credito) PagosVisiblesCliente() []Pago {
	var out []Pago
	for _, p := range c.Pagos {
		if p.Motivo != MotivoVentaCartera {
			out = append(out, p)
		}
	}
	return out
}

// calcular llena los campos derivados a partir de los pagos y las cuotas.
func (c *Credito) calcular(programadas []CuotaProg, hoy time.Time) {
	// La base suma decimales exactos (SUM de DECIMAL); aquí se suma en centavos
	// enteros para obtener el mismo valor y no arrastrar errores de coma flotante.
	var centavos int64
	for _, p := range c.Pagos {
		if p.abonaCapital() {
			centavos += int64(math.Round(p.Capital * 100))
		}
	}
	capital := float64(centavos) / 100
	c.Saldo = c.Financiado - capital
	c.InteresMes = float64(c.Saldo * c.Tasa)
	c.PazYSalvo = PazYSalvo(c.Saldo, c.Tasa)
	c.CuotasRestantes = MesesRestantes(c.Saldo, c.Tasa, c.Cuota)
	c.UltimaCuota = c.CuotasRestantes <= 1 && c.Saldo > 0
	c.CuotaVisual = c.Cuota
	if c.PazYSalvo < c.CuotaVisual {
		c.CuotaVisual = c.PazYSalvo
	}
	c.Plan = GenerarPlan(DatosPlan{
		MontoFinanciado: c.Financiado, Tasa: c.Tasa, Plazo: c.Plazo,
		ValorCuota: c.Cuota, ValorCuotaOriginal: c.CuotaOriginal, PrimeraCuota: c.PrimeraCuota,
		Pagos: c.pagosDeCuotaAsc(), CapitalAbonado: capital, Programadas: programadas,
	})
	c.CuotasPagadas = CuotasPagadas(c.Plan)
	c.PlazoProyectado = c.CuotasPagadas + c.CuotasRestantes
	for i := range c.Pagos {
		if c.Pagos[i].EsCuota() {
			c.UltimoPago = &c.Pagos[i]
			break
		}
	}
	if c.Estado == EstadoActivo && c.Saldo >= 1 {
		c.Mora = CalcularMora(c.Plan, hoy)
	}
}

// cargarCreditos lee créditos vigentes (no anulados) con sus equipos, pagos y
// cuotas pactadas en cuatro consultas, sin importar cuántos créditos sean. La
// aplicación anterior hacía entre dos y seis consultas por cada crédito.
func (s *Servicio) cargarCreditos(ctx context.Context, q db.Q, donde string, args ...any) ([]*Credito, error) {
	filas, err := db.Todas(ctx, q, `
		SELECT c.id_credito, c.id_cliente, cl.documento, cl.nombre_completo, cl.telefono,
		       c.estado, c.propietario_cartera, c.precio_venta, c.abono_inicial, c.monto_financiado,
		       c.tasa_interes_mensual, c.plazo_meses, c.valor_cuota, c.valor_cuota_original,
		       c.fecha_inicio, c.fecha_primera_cuota, c.valor_comision, c.imei,
		       c.notificado_bienvenida, c.fecha_notificacion, c.comentario_notificacion,
		       un.nombre_completo AS usuario_notifica
		FROM Creditos c
		JOIN Clientes cl ON c.id_cliente = cl.id_cliente
		LEFT JOIN Usuarios un ON c.id_usuario_notifica = un.id_usuario
		WHERE c.anulado = 0 AND (`+donde+`)
		ORDER BY c.id_credito ASC`, args...)
	if err != nil || len(filas) == 0 {
		return nil, err
	}

	creditos := make([]*Credito, 0, len(filas))
	porID := make(map[int64]*Credito, len(filas))
	imeiLegado := make(map[int64]string)
	ids := make([]any, 0, len(filas))
	for _, f := range filas {
		c := &Credito{
			ID: f.I("id_credito"), IDCliente: f.I("id_cliente"), Documento: f.S("documento"),
			Cliente: f.S("nombre_completo"), Telefono: f.S("telefono"), Estado: f.S("estado"),
			Propietario: f.S("propietario_cartera"), PrecioVenta: f.F("precio_venta"),
			AbonoInicial: f.F("abono_inicial"), Financiado: f.F("monto_financiado"),
			Tasa: f.F("tasa_interes_mensual"), Plazo: int(f.I("plazo_meses")), Cuota: f.F("valor_cuota"),
			CuotaOriginal: f.F("valor_cuota_original"), FechaInicio: f.T("fecha_inicio"),
			PrimeraCuota: f.T("fecha_primera_cuota"), Comision: f.F("valor_comision"),
			Notificado: f.B("notificado_bienvenida"), FechaNotificacion: f.T("fecha_notificacion"),
			NotaNotificacion: f.S("comentario_notificacion"), UsuarioNotifica: f.S("usuario_notifica"),
		}
		if c.Propietario == "" {
			c.Propietario = PropietarioDaTo
		}
		creditos = append(creditos, c)
		porID[c.ID] = c
		imeiLegado[c.ID] = f.S("imei")
		ids = append(ids, c.ID)
	}
	en := db.Lugares(len(ids))

	// Equipos de cada venta.
	equipos, err := db.Todas(ctx, q, `
		SELECT ci.id_credito, i.marca, i.modelo
		FROM Creditos_Items ci JOIN Inventario i ON ci.imei = i.imei
		WHERE ci.id_credito IN (`+en+`) ORDER BY ci.id_credito`, ids...)
	if err != nil {
		return nil, err
	}
	nombres := make(map[int64][]string)
	agregar := func(id int64, nombre string) {
		for _, n := range nombres[id] {
			if n == nombre {
				return
			}
		}
		nombres[id] = append(nombres[id], nombre)
	}
	for _, e := range equipos {
		agregar(e.I("id_credito"), strings.TrimSpace(e.S("marca")+" "+e.S("modelo")))
	}
	// Créditos antiguos sin filas en Creditos_Items: se usa el IMEI guardado en el crédito.
	var faltan []any
	for id, imei := range imeiLegado {
		if len(nombres[id]) == 0 && imei != "" {
			faltan = append(faltan, imei)
		}
	}
	if len(faltan) > 0 {
		legado, err := db.Todas(ctx, q, `SELECT imei, marca, modelo FROM Inventario WHERE imei IN (`+db.Lugares(len(faltan))+`)`, faltan...)
		if err != nil {
			return nil, err
		}
		porImei := make(map[string]string, len(legado))
		for _, e := range legado {
			porImei[e.S("imei")] = strings.TrimSpace(e.S("marca") + " " + e.S("modelo"))
		}
		for id, imei := range imeiLegado {
			if n, ok := porImei[imei]; ok && len(nombres[id]) == 0 {
				agregar(id, n)
			}
		}
	}
	for _, c := range creditos {
		if n := nombres[c.ID]; len(n) > 0 {
			c.Equipos = strings.Join(n, " + ")
		} else {
			c.Equipos = "Equipo / Producto"
		}
	}

	// Pagos vigentes, del más reciente al más antiguo.
	pagos, err := db.Todas(ctx, q, `
		SELECT p.id_pago, p.id_credito, p.monto_recibido, p.tipo_pago, p.capital_abonado, p.interes_cobrado,
		       p.fecha_pago, p.motivo_ingreso, cb.nombre_cuenta, u.nombre_completo AS cajero
		FROM Pagos p
		LEFT JOIN Cuentas_Bancarias cb ON p.id_cuenta = cb.id_cuenta
		LEFT JOIN Usuarios u ON p.id_usuario_registro = u.id_usuario
		WHERE p.anulado = 0 AND p.id_credito IN (`+en+`)
		ORDER BY p.fecha_pago DESC, p.id_pago DESC`, ids...)
	if err != nil {
		return nil, err
	}
	for _, p := range pagos {
		c := porID[p.I("id_credito")]
		if c == nil {
			continue
		}
		c.Pagos = append(c.Pagos, Pago{
			ID: p.I("id_pago"), IDCredito: c.ID, Monto: p.F("monto_recibido"), Tipo: p.S("tipo_pago"),
			Capital: p.F("capital_abonado"), Interes: p.F("interes_cobrado"), Fecha: p.T("fecha_pago"),
			Motivo: p.S("motivo_ingreso"), Cuenta: p.S("nombre_cuenta"), Cajero: p.S("cajero"),
		})
	}

	// Cuotas pactadas (Plan Separé).
	cuotas, err := db.Todas(ctx, q, `
		SELECT id_credito, numero_cuota, monto_esperado, fecha_vencimiento
		FROM Cuotas_Programadas WHERE id_credito IN (`+en+`)
		ORDER BY id_credito, numero_cuota ASC`, ids...)
	if err != nil {
		return nil, err
	}
	programadas := make(map[int64][]CuotaProg)
	for _, f := range cuotas {
		id := f.I("id_credito")
		programadas[id] = append(programadas[id], CuotaProg{Numero: int(f.I("numero_cuota")), Monto: f.F("monto_esperado"), Vencimiento: f.T("fecha_vencimiento")})
	}

	hoy := s.Hoy()
	for _, c := range creditos {
		c.calcular(programadas[c.ID], hoy)
	}
	return creditos, nil
}

// CreditosActivos devuelve todos los créditos activos con sus cálculos.
func (s *Servicio) CreditosActivos(ctx context.Context) ([]*Credito, error) {
	return s.cargarCreditos(ctx, s.DB.SQL, `c.estado = 'Activo'`)
}

// CreditoPorID devuelve un crédito vigente, o nil si no existe o fue anulado.
func (s *Servicio) CreditoPorID(ctx context.Context, id int64) (*Credito, error) {
	cs, err := s.cargarCreditos(ctx, s.DB.SQL, `c.id_credito = ?`, id)
	if err != nil || len(cs) == 0 {
		return nil, err
	}
	return cs[0], nil
}

// CreditosActivosDeCliente devuelve los créditos activos de un cliente.
func (s *Servicio) CreditosActivosDeCliente(ctx context.Context, idCliente int64) ([]*Credito, error) {
	return s.cargarCreditos(ctx, s.DB.SQL, `c.estado = 'Activo' AND c.id_cliente = ?`, idCliente)
}

// Cartera devuelve la cartera activa con saldo, ordenada por fecha de primera
// cuota, y la lista de quienes están en mora ordenada por días de atraso.
func (s *Servicio) Cartera(ctx context.Context) (todos []*Credito, enMora []*Credito, err error) {
	cs, err := s.CreditosActivos(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, c := range cs {
		if c.Saldo < 1 {
			continue
		}
		todos = append(todos, c)
		if c.Mora.EnMora {
			enMora = append(enMora, c)
		}
	}
	sort.SliceStable(todos, func(i, j int) bool { return todos[i].PrimeraCuota.Before(todos[j].PrimeraCuota) })
	sort.SliceStable(enMora, func(i, j int) bool { return enMora[i].Mora.Dias > enMora[j].Mora.Dias })
	return todos, enMora, nil
}

package services

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"github.com/judafago98/dato/internal/db"
)

// CategoriasInventario son las categorías del catálogo original, sin el
// emoji con que se mostraban (así se guardan en la base).
var CategoriasInventario = []string{"Celular", "Accesorios Celular", "Computador", "Ipad", "Video Juegos", "Electrodomesticos", "Otros"}

// catalogoBase son las marcas y modelos sugeridos de la aplicación anterior.
var catalogoBase = map[string]map[string][]string{
	"Celular":            {"Apple": {"iPhone 16 Pro Max", "iPhone 15"}, "Samsung": {"Galaxy S24"}, "Xiaomi": {}},
	"Accesorios Celular": {"Energía": {"Cargador", "Cable"}, "Audio": {"Audifonos"}, "Wearables": {"Reloj"}, "Otros": {"Pencil"}},
	"Computador":         {"Apple": {"MacBook Air", "MacBook Pro"}, "PC": {"Lenovo", "ASUS", "HP"}},
	"Ipad":               {"Apple": {"iPad Pro", "iPad Air", "iPad Mini", "iPad 10th Gen"}},
	"Video Juegos":       {"Consolas": {"PlayStation 5", "Xbox Series X", "Nintendo Switch"}, "Juegos Físicos": {"Juego PS5", "Juego Switch"}},
	"Electrodomesticos":  {"Cocina": {"Air Frayer", "Licuadora", "Cafetera", "Nevera", "Nevecon"}, "Hogar y Entretenimiento": {"TV", "Projector", "Lavadora"}},
	"Otros":              {"Complementos": {"APP TV", "Base Computador"}, "Repuestos": {}},
}

// Capacidades sugeridas según la categoría.
var (
	CapacidadesMoviles = []string{"64GB", "128GB", "256GB", "512GB", "1TB"}
	CapacidadesPC      = []string{"8GB RAM / 256GB SSD", "16GB RAM / 512GB SSD", "16GB RAM / 1TB SSD", "32GB RAM / 1TB SSD"}
	CapacidadesElectro = []string{"32 Pulgadas", "50 Pulgadas", "65 Pulgadas"}
)

// CondicionesEquipo son los valores de Inventario.tipo_ingreso.
var CondicionesEquipo = []string{"Nuevo", "Usado", "Retoma"}

// Bolsillo es un bolsillo de capital.
type Bolsillo struct {
	ID        int64
	Nombre    string
	Saldo     float64
	Inversion float64
}

// Bolsillos lista los bolsillos; el primero es la caja general.
func (s *Servicio) Bolsillos(ctx context.Context) ([]Bolsillo, error) {
	filas, err := db.Todas(ctx, s.DB.SQL, `SELECT id_bolsa, nombre_bolsa, saldo_actual, inversion_inicial FROM Bolsas_Capital ORDER BY id_bolsa ASC`)
	if err != nil {
		return nil, err
	}
	out := make([]Bolsillo, 0, len(filas))
	for _, f := range filas {
		out = append(out, Bolsillo{ID: f.I("id_bolsa"), Nombre: f.S("nombre_bolsa"), Saldo: f.F("saldo_actual"), Inversion: f.F("inversion_inicial")})
	}
	return out, nil
}

// SugerenciasInventario devuelve categoría → marca → modelos, uniendo el
// catálogo base con lo que ya se ha registrado en la base.
func (s *Servicio) SugerenciasInventario(ctx context.Context) (map[string]map[string][]string, error) {
	out := map[string]map[string][]string{}
	agregar := func(cat, marca, modelo string) {
		if cat == "" || marca == "" {
			return
		}
		if out[cat] == nil {
			out[cat] = map[string][]string{}
		}
		lista := out[cat][marca]
		if modelo != "" {
			for _, m := range lista {
				if m == modelo {
					return
				}
			}
			lista = append(lista, modelo)
		}
		out[cat][marca] = lista
	}
	for cat, marcas := range catalogoBase {
		for marca, modelos := range marcas {
			agregar(cat, marca, "")
			for _, m := range modelos {
				agregar(cat, marca, m)
			}
		}
	}
	filas, err := db.Todas(ctx, s.DB.SQL, `SELECT DISTINCT categoria, marca, modelo FROM Inventario WHERE eliminado = 0`)
	if err != nil {
		return nil, err
	}
	for _, f := range filas {
		agregar(f.S("categoria"), f.S("marca"), f.S("modelo"))
	}
	for _, marcas := range out {
		for marca := range marcas {
			sort.Strings(marcas[marca])
		}
	}
	return out, nil
}

// IngresoEntrada son los datos del formulario de ingreso de equipos.
type IngresoEntrada struct {
	Categoria   string  `json:"categoria"`
	Marca       string  `json:"marca"`
	Modelo      string  `json:"modelo"`
	Capacidad   string  `json:"capacidad"`
	Cantidad    int     `json:"cantidad"`
	Color       string  `json:"color"`
	IMEI        string  `json:"imei"`
	Condicion   string  `json:"condicion"`
	Proveedor   string  `json:"proveedor"`
	NIT         string  `json:"nit"`
	Celular     string  `json:"celular"`
	Factura     string  `json:"factura"`
	IDBolsa     int64   `json:"id_bolsa"`
	Costo       float64 `json:"costo"`
	PrecioVenta float64 `json:"precio_venta"`
}

func contiene(lista []string, v string) bool {
	for _, x := range lista {
		if x == v {
			return true
		}
	}
	return false
}

func imeiSistema() (string, error) {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "SYS-" + strings.ToUpper(hex.EncodeToString(b)), nil
}

// IngresarEquipos guarda uno o varios equipos y descuenta el costo del
// bolsillo elegido, todo en una sola transacción y con el bolsillo bloqueado
// para que dos ingresos simultáneos no gasten el mismo dinero.
func (s *Servicio) IngresarEquipos(ctx context.Context, a Actor, in *IngresoEntrada) ([]string, error) {
	in.Categoria = limpiar(in.Categoria, 60)
	in.Marca = limpiar(in.Marca, 80)
	in.Modelo = limpiar(strings.TrimSpace(limpiar(in.Modelo, 120)+" "+limpiar(in.Capacidad, 28)), 150)
	in.Color, in.IMEI = limpiar(in.Color, 60), limpiar(in.IMEI, 64)
	in.Proveedor, in.NIT, in.Celular, in.Factura = limpiar(in.Proveedor, 150), limpiar(in.NIT, 40), limpiar(in.Celular, 30), limpiar(in.Factura, 80)
	switch {
	case !contiene(CategoriasInventario, in.Categoria):
		return nil, invalido("Selecciona la categoría del equipo.")
	case in.Marca == "" || in.Modelo == "":
		return nil, invalido("Escribe la marca y el modelo.")
	case !contiene(CondicionesEquipo, in.Condicion):
		return nil, invalido("Selecciona el estado del equipo: Nuevo, Usado o Retoma.")
	case in.Cantidad < 1 || in.Cantidad > 200:
		return nil, invalido("La cantidad debe estar entre 1 y 200.")
	case in.Costo < 0 || in.PrecioVenta < 0 || !esEntero(in.Costo) || !esEntero(in.PrecioVenta):
		return nil, invalido("El costo y el precio deben ir en pesos, sin decimales ni valores negativos.")
	case in.IMEI != "" && in.Cantidad > 1:
		return nil, invalido("Para ingresar varias unidades deja el IMEI en blanco; el sistema asigna un código a cada una.")
	case strings.HasPrefix(strings.ToUpper(in.IMEI), "SYS-"):
		return nil, invalido("Los códigos que empiezan por SYS- los asigna el sistema. Escribe el IMEI real o deja el campo en blanco.")
	case in.IDBolsa <= 0:
		return nil, invalido("Selecciona con la plata de quién se compró.")
	}
	costoTotal := in.Costo * float64(in.Cantidad)
	hoy := s.Hoy().Format("2006-01-02")
	var imeis []string

	err := s.DB.Tx(ctx, func(tx *sql.Tx) error {
		b, err := db.Una(ctx, tx, `SELECT id_bolsa, nombre_bolsa, saldo_actual FROM Bolsas_Capital WHERE id_bolsa = ? FOR UPDATE`, in.IDBolsa)
		if err != nil {
			return err
		}
		if b == nil {
			return invalido("El bolsillo seleccionado no existe.")
		}
		if costoTotal > b.F("saldo_actual") {
			return conflicto("Ese bolsillo no tiene suficiente dinero para pagar esta mercancía. Disponible: %s, necesita: %s.", FmtCOP(b.F("saldo_actual")), FmtCOP(costoTotal))
		}
		for i := 0; i < in.Cantidad; i++ {
			imei := in.IMEI
			reactivar := false
			if imei == "" {
				if imei, err = imeiSistema(); err != nil {
					return err
				}
			} else {
				prev, err := db.Una(ctx, tx, `SELECT eliminado FROM Inventario WHERE imei = ? FOR UPDATE`, imei)
				if err != nil {
					return err
				}
				if prev != nil {
					if !prev.B("eliminado") {
						return conflicto("Ya existe un equipo con el IMEI %s.", imei)
					}
					reactivar = true
				}
			}
			if reactivar {
				// El IMEI se había retirado de bodega: se vuelve a usar la misma fila.
				_, err = tx.ExecContext(ctx, `
					UPDATE Inventario SET categoria=?, marca=?, modelo=?, tipo_ingreso=?, id_bolsa=?, costo_adquisicion=?, precio_venta_contado=?, estado='Disponible',
						id_usuario_registro=?, cantidad=1, color=?, factura=?, tienda_proveedor=?, nit_proveedor=?, celular_proveedor=?, fecha_compra=?,
						eliminado=0, eliminado_por=NULL, eliminado_en=NULL, motivo_eliminacion=NULL
					WHERE imei=?`,
					in.Categoria, in.Marca, in.Modelo, in.Condicion, in.IDBolsa, in.Costo, in.PrecioVenta, a.IDUsuario, in.Color, in.Factura, in.Proveedor, in.NIT, in.Celular, hoy, imei)
			} else {
				_, err = tx.ExecContext(ctx, `
					INSERT INTO Inventario (imei, categoria, marca, modelo, tipo_ingreso, id_bolsa, costo_adquisicion, precio_venta_contado, estado, id_usuario_registro, cantidad, color, factura, tienda_proveedor, nit_proveedor, celular_proveedor, fecha_compra)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'Disponible', ?, 1, ?, ?, ?, ?, ?, ?)`,
					imei, in.Categoria, in.Marca, in.Modelo, in.Condicion, in.IDBolsa, in.Costo, in.PrecioVenta, a.IDUsuario, in.Color, in.Factura, in.Proveedor, in.NIT, in.Celular, hoy)
			}
			if err != nil {
				if db.EsDuplicado(err) {
					return conflicto("Ya existe un equipo con el IMEI %s.", imei)
				}
				return err
			}
			imeis = append(imeis, imei)
		}
		if costoTotal > 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE Bolsas_Capital SET saldo_actual = saldo_actual - ? WHERE id_bolsa = ?`, costoTotal, in.IDBolsa); err != nil {
				return err
			}
		}
		return s.auditar(ctx, tx, a, "EQUIPO INGRESADO", fmt.Sprintf("Ingresó %d x %s %s por %s del bolsillo %s", in.Cantidad, in.Marca, in.Modelo, FmtCOP(costoTotal), b.S("nombre_bolsa")))
	})
	if err != nil {
		return nil, err
	}
	return imeis, nil
}

// EliminarEquipo retira un equipo disponible de la bodega y devuelve su costo
// al bolsillo con que se compró. El registro no se borra: queda marcado con
// motivo, fecha y usuario.
func (s *Servicio) EliminarEquipo(ctx context.Context, a Actor, imei, motivo string) error {
	motivo = limpiar(motivo, 255)
	if len([]rune(motivo)) < 5 {
		return invalido("Escribe el motivo (mínimo 5 letras).")
	}
	return s.DB.Tx(ctx, func(tx *sql.Tx) error {
		e, err := db.Una(ctx, tx, `SELECT imei, marca, modelo, estado, eliminado, costo_adquisicion, id_bolsa FROM Inventario WHERE imei = ? FOR UPDATE`, imei)
		if err != nil {
			return err
		}
		if e == nil || e.B("eliminado") {
			return noExiste("El equipo no existe en bodega.")
		}
		if e.S("estado") != InventarioDisponible {
			return conflicto("Solo se pueden retirar equipos disponibles. Este ya está vendido; anula primero la venta.")
		}
		usado, err := db.Una(ctx, tx, `SELECT COUNT(*) AS n FROM Creditos WHERE imei_retoma = ? AND anulado = 0`, imei)
		if err != nil {
			return err
		}
		if usado.I("n") > 0 {
			return conflicto("Este equipo entró como retoma de una venta vigente. Para retirarlo hay que anular esa venta.")
		}
		costo := e.F("costo_adquisicion")
		if costo > 0 {
			res, err := tx.ExecContext(ctx, `UPDATE Bolsas_Capital SET saldo_actual = saldo_actual + ? WHERE id_bolsa = ?`, costo, e.I("id_bolsa"))
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				// El bolsillo original ya no existe: el dinero vuelve a la caja general.
				if err := moverCajaGeneral(ctx, tx, costo); err != nil {
					return err
				}
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE Inventario SET eliminado = 1, eliminado_por = ?, eliminado_en = NOW(), motivo_eliminacion = ? WHERE imei = ?`, a.IDUsuario, motivo, imei); err != nil {
			return err
		}
		return s.auditar(ctx, tx, a, "EQUIPO ELIMINADO", fmt.Sprintf("Retiró de bodega %s %s (IMEI %s) y volvieron a caja %s. Motivo: %s", e.S("marca"), e.S("modelo"), imei, FmtCOP(costo), motivo))
	})
}

// ResumenBodega son los totales de la pestaña de equipos disponibles.
type ResumenBodega struct {
	Equipos    []db.Fila
	Invertido  float64
	Proyeccion float64
}

// EquiposDisponibles lista la bodega con sus totales.
func (s *Servicio) EquiposDisponibles(ctx context.Context) (*ResumenBodega, error) {
	filas, err := db.Todas(ctx, s.DB.SQL, `
		SELECT i.imei, i.tipo_ingreso, i.categoria, i.marca, i.modelo, i.color, b.nombre_bolsa, i.cantidad, i.costo_adquisicion, i.precio_venta_contado, i.fecha_compra
		FROM Inventario i LEFT JOIN Bolsas_Capital b ON i.id_bolsa = b.id_bolsa
		WHERE i.estado = 'Disponible' AND i.eliminado = 0
		ORDER BY i.categoria, i.marca, i.modelo`)
	if err != nil {
		return nil, err
	}
	r := &ResumenBodega{Equipos: filas}
	for _, f := range filas {
		n := float64(f.I("cantidad"))
		r.Invertido += f.F("costo_adquisicion") * n
		r.Proyeccion += f.F("precio_venta_contado") * n
	}
	return r, nil
}

// HistorialInventario lista todos los equipos con el cliente que los compró.
func (s *Servicio) HistorialInventario(ctx context.Context) ([]db.Fila, error) {
	return db.Todas(ctx, s.DB.SQL, `
		SELECT i.imei, CONCAT(i.marca, ' ', i.modelo) AS equipo, i.costo_adquisicion, IFNULL(cr.precio_venta, 0) AS precio_venta, i.estado, IFNULL(c.nombre_completo, 'Bodega') AS cliente, cr.id_credito
		FROM Inventario i
		LEFT JOIN Creditos_Items ci ON i.imei = ci.imei AND ci.id_credito IN (SELECT id_credito FROM Creditos WHERE anulado = 0)
		LEFT JOIN Creditos cr ON ci.id_credito = cr.id_credito
		LEFT JOIN Clientes c ON cr.id_cliente = c.id_cliente
		WHERE i.eliminado = 0
		ORDER BY i.estado ASC, i.marca, i.modelo`)
}

// AnaliticaInventario agrupa la bodega por categoría, de mayor a menor
// capital detenido (la aplicación anterior no ordenaba de verdad).
func (s *Servicio) AnaliticaInventario(ctx context.Context) ([]db.Fila, error) {
	return db.Todas(ctx, s.DB.SQL, `
		SELECT categoria,
			COUNT(CASE WHEN estado = 'Disponible' THEN 1 END) AS en_stock,
			SUM(CASE WHEN estado = 'Disponible' THEN costo_adquisicion ELSE 0 END) AS capital_detenido,
			COUNT(CASE WHEN estado = 'Vendido' THEN 1 END) AS vendidas,
			SUM(CASE WHEN estado = 'Vendido' THEN IFNULL(precio_venta_contado, 0) ELSE 0 END) AS ingreso_potencial
		FROM Inventario WHERE eliminado = 0
		GROUP BY categoria
		ORDER BY capital_detenido DESC`)
}

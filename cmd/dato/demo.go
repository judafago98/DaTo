package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/judafago98/dato/internal/config"
	"github.com/judafago98/dato/internal/db"
	"github.com/judafago98/dato/internal/security"
	"github.com/judafago98/dato/internal/services"
)

// datosDemo deja una base LOCAL lista para probar: crea las tablas con el
// esquema inferido, aplica las migraciones y carga datos inventados usando
// las mismas operaciones de la aplicación. Se niega a correr fuera de
// desarrollo, contra un servidor que no sea local o sobre una base con datos.
func datosDemo(ctx context.Context, cfg *config.Config, base *db.DB) error {
	if !cfg.EsDev() {
		return errors.New("datos-demo solo funciona con APP_ENV=dev")
	}
	if cfg.DBHost != "127.0.0.1" && cfg.DBHost != "localhost" {
		return errors.New("datos-demo solo funciona contra una base de datos local (DB_HOST=127.0.0.1)")
	}
	if f, err := db.Una(ctx, base.SQL, `SELECT COUNT(*) AS n FROM information_schema.tables WHERE table_schema = DATABASE()`); err != nil {
		return err
	} else if f.I("n") > 0 {
		return errors.New("la base ya tiene tablas; datos-demo solo carga sobre una base vacía")
	}
	esquema, err := os.ReadFile("sql/schema_inferido.sql")
	if err != nil {
		return fmt.Errorf("no se encontró sql/schema_inferido.sql (ejecuta desde la raíz del proyecto): %w", err)
	}
	// Primero se quitan los comentarios (pueden traer punto y coma) y luego se separan las sentencias.
	var sinComentarios []string
	for _, l := range strings.Split(string(esquema), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), "--") {
			sinComentarios = append(sinComentarios, l)
		}
	}
	for _, sentencia := range strings.Split(strings.Join(sinComentarios, "\n"), ";") {
		if s := strings.TrimSpace(sentencia); s != "" {
			if _, err := base.SQL.ExecContext(ctx, s); err != nil {
				return fmt.Errorf("esquema: %w", err)
			}
		}
	}
	if _, err := base.Migrar(ctx, false); err != nil {
		return err
	}

	// Usuarios, cargos y módulos
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	claveAdmin := "demo-" + hex.EncodeToString(b)
	hash, err := security.HashClave(claveAdmin)
	if err != nil {
		return err
	}
	ej := func(q string, args ...any) error {
		_, err := base.SQL.ExecContext(ctx, q, args...)
		return err
	}
	pasos := []error{
		ej(`INSERT INTO Roles (nombre_rol) VALUES ('Administrador'), ('Vendedor')`),
		ej(`INSERT INTO Usuarios (username, password_hash, nombre_completo, rol, activo) VALUES ('admin', ?, 'Administrador Demo', 'Administrador', 1), ('vendedor', ?, 'Vendedor Demo', 'Vendedor', 1)`, hash, hash),
		ej(`INSERT INTO Bolsas_Capital (nombre_bolsa, saldo_actual, inversion_inicial, fecha_creacion) VALUES ('Caja General', ?, ?, '2026-01-05')`, cfg.CapitalInicial, cfg.CapitalInicial),
		ej(`INSERT INTO Cuentas_Bancarias (nombre_cuenta) VALUES ('Bancolombia Ahorros'), ('Nequi'), ('Efectivo')`),
	}
	for _, m := range services.Modulos {
		pasos = append(pasos, ej(`INSERT INTO Modulos_Sistema (nombre_interno, nombre_visible) VALUES (?, ?)`, m.Interno, m.Visible))
	}
	pasos = append(pasos, ej(`INSERT INTO Permisos_Rol (id_role, id_modulo) SELECT r.id_role, m.id_modulo FROM Roles r, Modulos_Sistema m WHERE r.nombre_rol = 'Vendedor' AND m.nombre_interno IN ('simulador', 'inventario', 'clientes', 'ventas', 'pagos', 'vencimientos', 'notificar')`))
	for _, err := range pasos {
		if err != nil {
			return err
		}
	}

	svc := services.Nuevo(base, cfg)
	act := services.Actor{IDUsuario: 1, IP: "127.0.0.1"}
	hoy := svc.Hoy()
	dia := func(mesesAtras, d int) string {
		t := time.Date(hoy.Year(), hoy.Month(), 1, 0, 0, 0, 0, cfg.TZ).AddDate(0, -mesesAtras, d-1)
		if t.After(hoy) {
			t = hoy
		}
		return t.Format("2006-01-02")
	}

	clientes := [][]string{
		{"1010101010", "María Fernanda Ríos", "3001112233", "Bogotá"}, {"1020202020", "Carlos Andrés Peña", "3012223344", "Medellín"},
		{"1030303030", "Luisa Gómez Ortiz", "3023334455", "Cali"}, {"1040404040", "Jorge Iván Salazar", "3034445566", "Bogotá"},
		{"1050505050", "Paola Andrea Muñoz", "3045556677", "Pereira"}, {"1060606060", "Andrés Felipe Castro", "3056667788", "Bogotá"},
	}
	ids := map[string]int64{}
	for _, c := range clientes {
		id, err := svc.CrearCliente(ctx, act, &services.ClienteEntrada{Documento: c[0], Nombre: c[1], Telefono: c[2], Ciudad: c[3], Barrio: "Centro", Direccion: "Calle 1 # 2-3"})
		if err != nil {
			return err
		}
		ids[c[0]] = id
	}

	type equipo struct {
		cat, marca, modelo, cond, imei string
		costo, precio                  float64
	}
	equipos := []equipo{
		{"Celular", "Apple", "iPhone 15 128GB", "Nuevo", "350000000000001", 3100000, 3900000},
		{"Celular", "Apple", "iPhone 16 Pro Max 256GB", "Nuevo", "350000000000002", 5200000, 6400000},
		{"Celular", "Samsung", "Galaxy S24 256GB", "Nuevo", "350000000000003", 2900000, 3600000},
		{"Celular", "Xiaomi", "Redmi Note 13 256GB", "Nuevo", "350000000000004", 780000, 1100000},
		{"Computador", "Apple", "MacBook Air 16GB RAM / 512GB SSD", "Nuevo", "C02DEMO00001", 4300000, 5300000},
		{"Ipad", "Apple", "iPad Air 128GB", "Nuevo", "DMPDEMO00001", 2400000, 3000000},
		{"Video Juegos", "Consolas", "PlayStation 5", "Nuevo", "PS5DEMO00001", 2100000, 2650000},
		{"Electrodomesticos", "Hogar y Entretenimiento", "TV 50 Pulgadas", "Nuevo", "TVDEMO000001", 1300000, 1750000},
		{"Celular", "Apple", "iPhone 13 128GB", "Retoma", "350000000000009", 1200000, 1700000},
		{"Celular", "Samsung", "Galaxy A55 128GB", "Nuevo", "350000000000010", 1150000, 1500000},
		{"Celular", "Apple", "iPhone 15 256GB", "Nuevo", "350000000000011", 3500000, 4300000},
	}
	for _, e := range equipos {
		if _, err := svc.IngresarEquipos(ctx, act, &services.IngresoEntrada{Categoria: e.cat, Marca: e.marca, Modelo: e.modelo, Cantidad: 1, Color: "Negro", IMEI: e.imei, Condicion: e.cond, Proveedor: "Mayorista Demo", NIT: "900123456", Factura: "FV-" + e.imei[len(e.imei)-4:], IDBolsa: 1, Costo: e.costo, PrecioVenta: e.precio}); err != nil {
			return err
		}
	}
	if _, err := svc.IngresarEquipos(ctx, act, &services.IngresoEntrada{Categoria: "Accesorios Celular", Marca: "Energía", Modelo: "Cargador", Cantidad: 5, Condicion: "Nuevo", Proveedor: "Mayorista Demo", IDBolsa: 1, Costo: 35000, PrecioVenta: 70000}); err != nil {
		return err
	}

	type venta struct {
		in    services.VentaEntrada
		pagos []struct {
			monto float64
			fecha string
			tipo  string
		}
	}
	p := func(monto float64, fecha, tipo string) struct {
		monto float64
		fecha string
		tipo  string
	} {
		return struct {
			monto float64
			fecha string
			tipo  string
		}{monto, fecha, tipo}
	}
	ventas := []venta{
		{in: services.VentaEntrada{Tipo: services.VentaFinanciado, IDCliente: ids["1010101010"], IMEIs: []string{"350000000000001"}, FechaVenta: dia(4, 10), FechaPrimeraCuota: dia(3, 10), Precio: 3900000, AbonoEfectivo: 900000, Plazo: 6, Tasa: 3, Comision: 80000, VendedorNuevo: "Laura Demo", IDCuenta: 1},
			pagos: append([]struct {
				monto float64
				fecha string
				tipo  string
			}{}, p(0, dia(3, 9), services.PagoNormal), p(0, dia(2, 10), services.PagoNormal), p(0, dia(1, 8), services.PagoNormal))},
		{in: services.VentaEntrada{Tipo: services.VentaFinanciado, IDCliente: ids["1020202020"], IMEIs: []string{"350000000000003"}, FechaVenta: dia(3, 5), FechaPrimeraCuota: dia(2, 5), Precio: 3600000, AbonoEfectivo: 600000, Plazo: 8, Tasa: 3, Comision: 70000, Vendedor: "Laura Demo", IDCuenta: 2},
			pagos: append([]struct {
				monto float64
				fecha string
				tipo  string
			}{}, p(0, dia(2, 6), services.PagoNormal))},
		{in: services.VentaEntrada{Tipo: services.VentaFinanciado, IDCliente: ids["1030303030"], IMEIs: []string{"C02DEMO00001"}, FechaVenta: dia(2, 15), FechaPrimeraCuota: dia(1, 15), Precio: 5300000, AbonoEfectivo: 1300000, Plazo: 10, Tasa: 2, Comision: 100000, Vendedor: "Laura Demo", IDCuenta: 1},
			pagos: append([]struct {
				monto float64
				fecha string
				tipo  string
			}{}, p(0, dia(1, 14), services.PagoNormal), p(1000000, dia(0, 2), services.PagoReduceCuota))},
		{in: services.VentaEntrada{Tipo: services.VentaContado, IDCliente: ids["1040404040"], IMEIs: []string{"PS5DEMO00001"}, FechaVenta: dia(1, 20), FechaPrimeraCuota: dia(1, 20), Precio: 2650000, Comision: 40000, Vendedor: "Laura Demo", IDCuenta: 3}},
		{in: services.VentaEntrada{Tipo: services.VentaFondeo, IDCliente: ids["1050505050"], IMEIs: []string{"350000000000002"}, FechaVenta: dia(2, 1), FechaPrimeraCuota: dia(1, 1), Precio: 6400000, AbonoEfectivo: 1400000, Plazo: 12, Tasa: 3, Comision: 120000, Vendedor: "Laura Demo", IDCuenta: 1},
			pagos: append([]struct {
				monto float64
				fecha string
				tipo  string
			}{}, p(0, dia(1, 1), services.PagoNormal), p(0, dia(0, 1), services.PagoNormal))},
		{in: services.VentaEntrada{Tipo: services.VentaFinanciado, IDCliente: ids["1060606060"], IMEIs: []string{"DMPDEMO00001"}, IMEIRetoma: "350000000000009", FechaVenta: dia(1, 3), FechaPrimeraCuota: dia(0, 3), Precio: 3000000, AbonoEfectivo: 300000, Plazo: 6, Tasa: 3, Comision: 60000, Vendedor: "Laura Demo", IDCuenta: 2}},
	}
	for i, v := range ventas {
		in := v.in
		id, err := svc.RegistrarVenta(ctx, act, &in)
		if err != nil {
			return fmt.Errorf("venta demo %d: %w", i+1, err)
		}
		for _, pg := range v.pagos {
			monto := pg.monto
			if monto == 0 { // cero significa "la cuota exacta del crédito"
				c, err := svc.CreditoPorID(ctx, id)
				if err != nil {
					return err
				}
				monto = c.Cuota
			}
			if _, err := svc.RegistrarPago(ctx, act, &services.PagoEntrada{IDCredito: id, Monto: monto, Fecha: pg.fecha, Tipo: pg.tipo, IDCuenta: 1}); err != nil {
				return fmt.Errorf("pago demo de la venta %d: %w", i+1, err)
			}
		}
	}
	if _, err := svc.RegistrarGasto(ctx, act, &services.GastoEntrada{Tipo: services.TipoGastoOperativo, Descripcion: "Arriendo local", Monto: 900000, Fecha: dia(1, 5)}); err != nil {
		return err
	}
	if _, err := svc.RegistrarGasto(ctx, act, &services.GastoEntrada{Tipo: services.TipoGastoCadena, Descripcion: "Cadena grupo 2", Monto: 500000, Fecha: dia(0, 1)}); err != nil {
		return err
	}
	if _, err := svc.RegistrarFondeo(ctx, act, &services.FondeoEntrada{Prestamista: "Fondo Suárez", Invertido: 10000000, Retorno: 11500000, Fecha: dia(2, 12), IDCuenta: 1}); err != nil {
		return err
	}
	if err := svc.GuardarLlaveDePago(ctx, act, "@DATO123", "DaTo Tecnología SAS", "Envía el comprobante por WhatsApp."); err != nil {
		return err
	}
	fmt.Println("Datos de ejemplo cargados.")
	fmt.Println("  Usuario administrador: admin")
	fmt.Println("  Usuario vendedor:      vendedor")
	fmt.Println("  Contraseña de ambos:  ", claveAdmin)
	fmt.Println("  Cédula de prueba para el portal: 1010101010")
	return nil
}

package db

import (
	"context"
	"fmt"
	"strings"
)

// Los cambios de esquema que necesita la versión en Go (MIGRATION_BLUEPRINT,
// sección 7.3). Todos son aditivos: columnas nuevas con valor por defecto,
// tablas nuevas e índices. Ninguno borra ni modifica datos existentes, y la
// aplicación anterior sigue funcionando sobre la misma base.
//
// Se aplican con `dato migrar`, nunca de forma automática al arrancar. Cada
// paso comprueba antes si ya está hecho, así que se puede repetir sin riesgo.

type paso struct {
	desc   string
	existe func(ctx context.Context, d *DB) (bool, error)
	sql    string
}

func columna(tabla, col string) func(context.Context, *DB) (bool, error) {
	return func(ctx context.Context, d *DB) (bool, error) {
		f, err := Una(ctx, d.SQL, `SELECT COUNT(*) AS n FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = ?`, tabla, col)
		if err != nil {
			return false, err
		}
		return f.I("n") > 0, nil
	}
}

func tabla(nombre string) func(context.Context, *DB) (bool, error) {
	return func(ctx context.Context, d *DB) (bool, error) {
		f, err := Una(ctx, d.SQL, `SELECT COUNT(*) AS n FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?`, nombre)
		if err != nil {
			return false, err
		}
		return f.I("n") > 0, nil
	}
}

func indice(tablaN, nombre string) func(context.Context, *DB) (bool, error) {
	return func(ctx context.Context, d *DB) (bool, error) {
		f, err := Una(ctx, d.SQL, `SELECT COUNT(*) AS n FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND INDEX_NAME = ?`, tablaN, nombre)
		if err != nil {
			return false, err
		}
		return f.I("n") > 0, nil
	}
}

func agregarColumna(tablaN, col, definicion, desc string) paso {
	return paso{desc: desc, existe: columna(tablaN, col), sql: fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", tablaN, col, definicion)}
}

func agregarIndice(tablaN, nombre, columnas string) paso {
	return paso{desc: "índice " + nombre, existe: indice(tablaN, nombre), sql: fmt.Sprintf("CREATE INDEX %s ON %s (%s)", nombre, tablaN, columnas)}
}

var pasos = []paso{
	// Decisión 8: anular sin borrar, con motivo, fecha y usuario.
	agregarColumna("Pagos", "anulado", "TINYINT(1) NOT NULL DEFAULT 0", "Pagos: marca de anulado"),
	agregarColumna("Pagos", "anulado_por", "INT NULL", "Pagos: quién anuló"),
	agregarColumna("Pagos", "anulado_en", "DATETIME NULL", "Pagos: cuándo se anuló"),
	agregarColumna("Pagos", "motivo_anulacion", "VARCHAR(255) NULL", "Pagos: motivo de anulación"),
	agregarColumna("Pagos", "valor_cuota_previa", "DECIMAL(15,2) NULL", "Pagos: cuota que tenía el crédito antes de un abono que la cambió"),
	agregarColumna("Creditos", "anulado", "TINYINT(1) NOT NULL DEFAULT 0", "Creditos: marca de anulado"),
	agregarColumna("Creditos", "anulado_por", "INT NULL", "Creditos: quién anuló"),
	agregarColumna("Creditos", "anulado_en", "DATETIME NULL", "Creditos: cuándo se anuló"),
	agregarColumna("Creditos", "motivo_anulacion", "VARCHAR(255) NULL", "Creditos: motivo de anulación"),
	agregarColumna("Gastos_Operativos", "anulado", "TINYINT(1) NOT NULL DEFAULT 0", "Gastos: marca de anulado"),
	agregarColumna("Gastos_Operativos", "anulado_por", "INT NULL", "Gastos: quién anuló"),
	agregarColumna("Gastos_Operativos", "anulado_en", "DATETIME NULL", "Gastos: cuándo se anuló"),
	agregarColumna("Inventario", "eliminado", "TINYINT(1) NOT NULL DEFAULT 0", "Inventario: marca de eliminado"),
	agregarColumna("Inventario", "eliminado_por", "INT NULL", "Inventario: quién eliminó"),
	agregarColumna("Inventario", "eliminado_en", "DATETIME NULL", "Inventario: cuándo se eliminó"),
	agregarColumna("Inventario", "motivo_eliminacion", "VARCHAR(255) NULL", "Inventario: motivo de eliminación"),
	// Decisión 9: cada retoma se usa en una sola venta.
	agregarColumna("Creditos", "imei_retoma", "VARCHAR(64) NULL", "Creditos: equipo recibido como parte de pago"),
	// Usuarios: poder desactivar sin borrar.
	agregarColumna("Usuarios", "activo", "TINYINT(1) NOT NULL DEFAULT 1", "Usuarios: activo o desactivado"),
	{
		desc: "Usuarios.password_hash con espacio para el hash bcrypt (60 caracteres)",
		existe: func(ctx context.Context, d *DB) (bool, error) {
			f, err := Una(ctx, d.SQL, `SELECT CHARACTER_MAXIMUM_LENGTH AS n FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'Usuarios' AND COLUMN_NAME = 'password_hash'`)
			if err != nil || f == nil {
				return false, err
			}
			return f.I("n") >= 100, nil
		},
		sql: "ALTER TABLE Usuarios MODIFY COLUMN password_hash VARCHAR(255) NOT NULL",
	},
	{
		desc:   "tabla Configuracion (llave de pago y otros valores que cambia un administrador)",
		existe: tabla("Configuracion"),
		sql: `CREATE TABLE Configuracion (
			clave VARCHAR(64) NOT NULL PRIMARY KEY,
			valor TEXT,
			actualizado_en DATETIME NULL,
			actualizado_por INT NULL
		)`,
	},
	{
		// Decisión 11: control de lo que DaTo recibe de créditos vendidos al fondo y debe entregarle.
		desc:   "tabla Entregas_Fondo (dinero entregado al fondo externo)",
		existe: tabla("Entregas_Fondo"),
		sql: `CREATE TABLE Entregas_Fondo (
			id_entrega INT AUTO_INCREMENT PRIMARY KEY,
			monto DECIMAL(15,2) NOT NULL,
			fecha_entrega DATE NOT NULL,
			nota VARCHAR(255) NULL,
			id_usuario_registro INT NULL,
			creado_en DATETIME NOT NULL,
			anulado TINYINT(1) NOT NULL DEFAULT 0,
			anulado_por INT NULL,
			anulado_en DATETIME NULL
		)`,
	},
	{
		// Decisión 14: evolución del patrimonio frente al capital inicial.
		desc:   "tabla Patrimonio_Diario (foto diaria para el gráfico de evolución)",
		existe: tabla("Patrimonio_Diario"),
		sql: `CREATE TABLE Patrimonio_Diario (
			fecha DATE NOT NULL PRIMARY KEY,
			patrimonio DECIMAL(18,2) NOT NULL,
			caja DECIMAL(18,2) NOT NULL,
			bodega DECIMAL(18,2) NOT NULL,
			cartera DECIMAL(18,2) NOT NULL,
			pasivos DECIMAL(18,2) NOT NULL,
			actualizado_en DATETIME NOT NULL
		)`,
	},
	// Índices recomendados en la auditoría (sección 3.3).
	agregarIndice("Pagos", "idx_go_pagos_credito", "id_credito, motivo_ingreso"),
	agregarIndice("Pagos", "idx_go_pagos_fecha", "fecha_pago"),
	agregarIndice("Creditos", "idx_go_creditos_estado", "estado, propietario_cartera"),
	agregarIndice("Creditos", "idx_go_creditos_cliente", "id_cliente"),
	agregarIndice("Creditos_Items", "idx_go_items_credito", "id_credito"),
	agregarIndice("Creditos_Items", "idx_go_items_imei", "imei"),
	agregarIndice("Inventario", "idx_go_inventario_estado", "estado"),
	agregarIndice("Gastos_Operativos", "idx_go_gastos_tipo", "tipo_gasto, estado_pago"),
}

// Migrar aplica los pasos pendientes. Si soloVer es verdadero no cambia nada
// y solo informa qué haría. Devuelve una línea por paso.
func (d *DB) Migrar(ctx context.Context, soloVer bool) ([]string, error) {
	var informe []string
	for _, p := range pasos {
		ya, err := p.existe(ctx, d)
		if err != nil {
			return informe, fmt.Errorf("%s: %w", p.desc, err)
		}
		if ya {
			informe = append(informe, "ya estaba   "+p.desc)
			continue
		}
		if soloVer {
			informe = append(informe, "PENDIENTE   "+p.desc+"\n              "+strings.Join(strings.Fields(p.sql), " "))
			continue
		}
		if _, err := d.SQL.ExecContext(ctx, p.sql); err != nil {
			return informe, fmt.Errorf("%s: %w", p.desc, err)
		}
		informe = append(informe, "aplicado    "+p.desc)
	}
	return informe, nil
}

// MigracionesPendientes cuenta los pasos que faltan. La aplicación se niega a
// arrancar si hay alguno, para no fallar a mitad de una operación.
func (d *DB) MigracionesPendientes(ctx context.Context) (int, error) {
	n := 0
	for _, p := range pasos {
		ya, err := p.existe(ctx, d)
		if err != nil {
			return 0, err
		}
		if !ya {
			n++
		}
	}
	return n, nil
}

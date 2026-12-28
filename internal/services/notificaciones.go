package services

import (
	"context"
	"fmt"
	"strings"

	"github.com/judafago98/dato/internal/db"
)

// MensajeWhatsApp arma el texto para copiar y enviar al cliente. Son los
// mismos dos mensajes de la aplicación anterior (bienvenida y estado de
// cuenta), con el enlace del portal tomado de la configuración y, si hay una
// llave de pago vigente, los datos para pagar.
func (s *Servicio) MensajeWhatsApp(c *Credito, llave *LlavePago) string {
	var b strings.Builder
	dia := c.DiaDePago()
	if c.Notificado {
		ultimoValor, ultimaFecha := "$0", "N/A"
		if c.UltimoPago != nil {
			ultimoValor, ultimaFecha = FmtCOP(c.UltimoPago.Monto), c.UltimoPago.Fecha.Format("2006-01-02")
		}
		fmt.Fprintf(&b, "¡Hola %s! Te saludamos de DaTo.\n\nEste es el estado de cuenta de tu crédito:\n💵 *Cuota Mensual:* %s\n💳 *Último Pago Recibido:* %s el %s\n\n*💰 Si deseas pagar la totalidad hoy (Paz y Salvo): %s*\n\nRecuerda que tu fecha límite de pago es el día %d de cada mes.",
			c.Cliente, FmtCOP(c.CuotaVisual), ultimoValor, ultimaFecha, FmtCOP(c.PazYSalvo), dia)
	} else {
		fmt.Fprintf(&b, "¡Hola %s! Te damos la bienvenida a la familia DaTo. 🎉\n\nTu crédito ya se encuentra activo. Para consultar tu estado de cuenta en tiempo real, ingresa a nuestro aplicativo exclusivo para clientes:\n\n🌐 *Enlace:* %s\n🔑 *Tu Usuario de Acceso:* %s\n\nEste es tu resumen inicial:\n💵 *Cuota Mensual:* %s\n🗓️ *Fecha límite:* El día %d de cada mes.",
			c.Cliente, s.Cfg.PublicBaseURL, c.Documento, FmtCOP(c.CuotaVisual), dia)
	}
	if llave.Visible() {
		fmt.Fprintf(&b, "\n\n🏦 *Para pagar usa esta llave:* %s", llave.Llave)
		if llave.Titular != "" {
			fmt.Fprintf(&b, " (a nombre de %s)", llave.Titular)
		}
		if llave.Nota != "" {
			fmt.Fprintf(&b, "\n%s", llave.Nota)
		}
	}
	if !c.Notificado {
		b.WriteString("\n\n¡Gracias por confiar en tecnología con respaldo!")
	}
	return b.String()
}

// MarcarNotificado deja constancia de que al cliente se le envió la bienvenida.
func (s *Servicio) MarcarNotificado(ctx context.Context, a Actor, idCredito int64, fecha, nota string) error {
	f, err := s.parseFecha(fecha, "notificación")
	if err != nil {
		return err
	}
	if f.After(s.Hoy()) {
		return invalido("La fecha de notificación no puede ser futura.")
	}
	res, err := s.DB.SQL.ExecContext(ctx, `
		UPDATE Creditos SET notificado_bienvenida = 1, fecha_notificacion = ?, comentario_notificacion = ?, id_usuario_notifica = ?
		WHERE id_credito = ? AND anulado = 0 AND estado = 'Activo'`, f.Format("2006-01-02")+" 12:00:00", limpiar(nota, 255), a.IDUsuario, idCredito)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return noExiste("El crédito no existe o ya no está activo.")
	}
	return s.Auditar(ctx, a, "BIENVENIDA ENVIADA", fmt.Sprintf("Marcó notificado al crédito %d con fecha %s", idCredito, f.Format("2006-01-02")))
}

// Contratos lista todas las ventas, vigentes y anuladas, con su ganancia real
// (app.py:1769-1786). Los pagos anulados no cuentan.
func (s *Servicio) Contratos(ctx context.Context) ([]db.Fila, error) {
	return db.Todas(ctx, s.DB.SQL, `
		SELECT c.id_credito, cl.nombre_completo AS cliente, c.fecha_inicio, c.anulado, c.motivo_anulacion,
			(SELECT GROUP_CONCAT(inv.modelo SEPARATOR ' + ') FROM Creditos_Items ci JOIN Inventario inv ON ci.imei = inv.imei WHERE ci.id_credito = c.id_credito) AS equipo,
			c.estado, IFNULL(c.propietario_cartera, 'DaTo') AS propietario,
			IFNULL((SELECT SUM(inv.costo_adquisicion) FROM Creditos_Items ci JOIN Inventario inv ON ci.imei = inv.imei WHERE ci.id_credito = c.id_credito), 0) AS costo,
			c.precio_venta,
			IFNULL((SELECT SUM(monto_recibido) FROM Pagos p WHERE p.id_credito = c.id_credito AND p.anulado = 0 AND p.motivo_ingreso NOT IN ('Venta de Cartera a Externo')), 0) AS recaudado,
			(c.monto_financiado - IFNULL((SELECT SUM(capital_abonado) FROM Pagos p WHERE p.id_credito = c.id_credito AND p.anulado = 0 AND p.motivo_ingreso NOT IN ('Cruce Retoma Bodega', 'Abono Inicial (Factura)', 'Ingreso Retoma Bodega', 'Venta de Cartera a Externo')), 0)) AS deuda,
			c.valor_comision,
			CASE
				WHEN c.propietario_cartera = 'Fondo Externo' THEN (c.precio_venta - IFNULL((SELECT SUM(inv.costo_adquisicion) FROM Creditos_Items ci JOIN Inventario inv ON ci.imei = inv.imei WHERE ci.id_credito = c.id_credito), 0) - c.valor_comision)
				ELSE (IFNULL((SELECT SUM(monto_recibido) FROM Pagos p WHERE p.id_credito = c.id_credito AND p.anulado = 0 AND p.motivo_ingreso IN ('Pago Contado', 'Abono Inicial (Factura)', 'Cruce Retoma Bodega', 'Pago Cuotas')), 0) - IFNULL((SELECT SUM(inv.costo_adquisicion) FROM Creditos_Items ci JOIN Inventario inv ON ci.imei = inv.imei WHERE ci.id_credito = c.id_credito), 0) - c.valor_comision)
			END AS ganancia_real,
			u.nombre_completo AS usuario
		FROM Creditos c JOIN Clientes cl ON c.id_cliente = cl.id_cliente LEFT JOIN Usuarios u ON c.id_usuario_registro = u.id_usuario
		ORDER BY c.fecha_inicio DESC, c.id_credito DESC`)
}

// VentasAnulables lista las ventas vigentes para el formulario de anulación.
func (s *Servicio) VentasAnulables(ctx context.Context) ([]db.Fila, error) {
	return db.Todas(ctx, s.DB.SQL, `
		SELECT c.id_credito, cl.nombre_completo, c.precio_venta, c.fecha_inicio, c.estado
		FROM Creditos c JOIN Clientes cl ON c.id_cliente = cl.id_cliente
		WHERE c.anulado = 0 ORDER BY c.id_credito DESC`)
}

// Anulaciones lista lo que se ha anulado, para consulta.
func (s *Servicio) Anulaciones(ctx context.Context) ([]db.Fila, error) {
	return db.Todas(ctx, s.DB.SQL, `
		SELECT 'Venta' AS tipo, c.id_credito AS numero, cl.nombre_completo AS cliente, c.precio_venta AS valor, c.anulado_en, c.motivo_anulacion AS motivo, u.nombre_completo AS usuario
		FROM Creditos c JOIN Clientes cl ON c.id_cliente = cl.id_cliente LEFT JOIN Usuarios u ON c.anulado_por = u.id_usuario
		WHERE c.anulado = 1
		UNION ALL
		SELECT 'Pago', p.id_pago, cl.nombre_completo, p.monto_recibido, p.anulado_en, p.motivo_anulacion, u.nombre_completo
		FROM Pagos p JOIN Creditos c ON p.id_credito = c.id_credito JOIN Clientes cl ON c.id_cliente = cl.id_cliente LEFT JOIN Usuarios u ON p.anulado_por = u.id_usuario
		WHERE p.anulado = 1 AND c.anulado = 0
		UNION ALL
		SELECT 'Equipo', 0, CONCAT(IFNULL(i.marca, ''), ' ', IFNULL(i.modelo, ''), ' (', i.imei, ')'), i.costo_adquisicion, i.eliminado_en, i.motivo_eliminacion, u.nombre_completo
		FROM Inventario i LEFT JOIN Usuarios u ON i.eliminado_por = u.id_usuario
		WHERE i.eliminado = 1
		ORDER BY anulado_en DESC LIMIT 200`)
}

// Auditoria devuelve los últimos registros de la bitácora. Incluye los
// eventos sin usuario (por ejemplo ingresos fallidos), que antes no se veían.
func (s *Servicio) Auditoria(ctx context.Context, limite int) ([]db.Fila, error) {
	return db.Todas(ctx, s.DB.SQL, `
		SELECT l.fecha_hora, IFNULL(u.nombre_completo, '—') AS usuario, l.accion, l.detalle, l.ip_address
		FROM Log_Auditoria l LEFT JOIN Usuarios u ON l.id_usuario = u.id_usuario
		ORDER BY l.fecha_hora DESC, l.id_log DESC LIMIT ?`, limite)
}

// GastosProveedorAntiguos lista los registros viejos de "Pago a Proveedor de
// Mercancía", que siguen contando en las cifras y están pendientes de revisar
// (decisión 10).
func (s *Servicio) GastosProveedorAntiguos(ctx context.Context) ([]db.Fila, error) {
	return db.Todas(ctx, s.DB.SQL, `
		SELECT g.id_gasto, g.fecha_gasto, g.descripcion, g.monto, u.nombre_completo AS usuario
		FROM Gastos_Operativos g LEFT JOIN Usuarios u ON g.id_usuario_registro = u.id_usuario
		WHERE g.anulado = 0 AND g.tipo_gasto = 'Pago a Proveedor de Mercancía'
		ORDER BY g.fecha_gasto DESC`)
}

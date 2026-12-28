-- =====================================================================
-- ESQUEMA INFERIDO. SOLO PARA DESARROLLO Y PRUEBAS LOCALES.
--
-- El repositorio original no trae ningún DDL: estas 17 tablas se dedujeron
-- de las 129 consultas de app.py (ver MIGRATION_BLUEPRINT, sección 3.1).
-- Nombres de tablas y columnas coinciden con los que usa el código; los
-- tipos, tamaños, índices y llaves son una suposición razonable.
--
-- NO ejecutar contra TiDB Cloud. Cuando la base real vuelva a encenderse se
-- reemplaza por el resultado de SHOW CREATE TABLE (sql/schema.sql).
-- =====================================================================

CREATE TABLE IF NOT EXISTS Usuarios (
  id_usuario INT AUTO_INCREMENT PRIMARY KEY,
  username VARCHAR(60) NOT NULL UNIQUE,
  password_hash VARCHAR(50) NOT NULL,
  nombre_completo VARCHAR(150) NOT NULL,
  rol VARCHAR(60) NOT NULL
);

CREATE TABLE IF NOT EXISTS Roles (
  id_role INT AUTO_INCREMENT PRIMARY KEY,
  nombre_rol VARCHAR(60) NOT NULL UNIQUE
);

CREATE TABLE IF NOT EXISTS Modulos_Sistema (
  id_modulo INT AUTO_INCREMENT PRIMARY KEY,
  nombre_interno VARCHAR(40) NOT NULL UNIQUE,
  nombre_visible VARCHAR(80) NOT NULL
);

CREATE TABLE IF NOT EXISTS Permisos_Rol (
  id_role INT NOT NULL,
  id_modulo INT NOT NULL,
  PRIMARY KEY (id_role, id_modulo)
);

CREATE TABLE IF NOT EXISTS Log_Auditoria (
  id_log BIGINT AUTO_INCREMENT PRIMARY KEY,
  id_usuario INT NULL,
  accion VARCHAR(60) NOT NULL,
  detalle TEXT,
  ip_address VARCHAR(64),
  fecha_hora DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS Clientes (
  id_cliente INT AUTO_INCREMENT PRIMARY KEY,
  documento VARCHAR(30) NOT NULL UNIQUE,
  nombre_completo VARCHAR(150) NOT NULL,
  telefono VARCHAR(30),
  direccion VARCHAR(200),
  barrio VARCHAR(100),
  ciudad VARCHAR(100),
  correo VARCHAR(150),
  empresa VARCHAR(150),
  fecha_registro DATE,
  id_usuario_registro INT
);

CREATE TABLE IF NOT EXISTS Bolsas_Capital (
  id_bolsa INT AUTO_INCREMENT PRIMARY KEY,
  nombre_bolsa VARCHAR(120) NOT NULL,
  saldo_actual DECIMAL(15,2) NOT NULL DEFAULT 0,
  inversion_inicial DECIMAL(15,2) NOT NULL DEFAULT 0,
  fecha_creacion DATE
);

CREATE TABLE IF NOT EXISTS Cuentas_Bancarias (
  id_cuenta INT AUTO_INCREMENT PRIMARY KEY,
  nombre_cuenta VARCHAR(120) NOT NULL
);

CREATE TABLE IF NOT EXISTS Vendedores (
  id_vendedor INT AUTO_INCREMENT PRIMARY KEY,
  nombre VARCHAR(120) NOT NULL UNIQUE
);

CREATE TABLE IF NOT EXISTS Inventario (
  imei VARCHAR(64) NOT NULL PRIMARY KEY,
  categoria VARCHAR(60),
  marca VARCHAR(80),
  modelo VARCHAR(150),
  tipo_ingreso VARCHAR(20),
  id_bolsa INT,
  costo_adquisicion DECIMAL(15,2) NOT NULL DEFAULT 0,
  precio_venta_contado DECIMAL(15,2),
  estado VARCHAR(20),
  id_usuario_registro INT,
  cantidad INT NOT NULL DEFAULT 1,
  color VARCHAR(60),
  factura VARCHAR(80),
  tienda_proveedor VARCHAR(150),
  nit_proveedor VARCHAR(40),
  celular_proveedor VARCHAR(30),
  fecha_compra DATE
);

CREATE TABLE IF NOT EXISTS Creditos (
  id_credito INT AUTO_INCREMENT PRIMARY KEY,
  id_cliente INT NOT NULL,
  imei VARCHAR(64),
  precio_venta DECIMAL(15,2) NOT NULL DEFAULT 0,
  abono_inicial DECIMAL(15,2) NOT NULL DEFAULT 0,
  monto_financiado DECIMAL(15,2) NOT NULL DEFAULT 0,
  tasa_interes_mensual DECIMAL(6,4) NOT NULL DEFAULT 0,
  plazo_meses INT NOT NULL DEFAULT 0,
  valor_cuota DECIMAL(15,2) NOT NULL DEFAULT 0,
  valor_cuota_original DECIMAL(15,2),
  estado VARCHAR(20) NOT NULL,
  fecha_inicio DATE,
  fecha_primera_cuota DATE,
  valor_comision DECIMAL(15,2) NOT NULL DEFAULT 0,
  asesor_comision VARCHAR(120),
  estado_comision VARCHAR(20),
  fecha_pago_comision DATE,
  id_usuario_registro INT,
  id_cuenta INT,
  propietario_cartera VARCHAR(30),
  notificado_bienvenida TINYINT(1) NOT NULL DEFAULT 0,
  fecha_notificacion DATETIME,
  comentario_notificacion VARCHAR(255),
  id_usuario_notifica INT
);

CREATE TABLE IF NOT EXISTS Creditos_Items (
  id_item INT AUTO_INCREMENT PRIMARY KEY,
  id_credito INT NOT NULL,
  imei VARCHAR(64) NOT NULL
);

CREATE TABLE IF NOT EXISTS Cuotas_Programadas (
  id_cuota INT AUTO_INCREMENT PRIMARY KEY,
  id_credito INT NOT NULL,
  numero_cuota INT NOT NULL,
  monto_esperado DECIMAL(15,2) NOT NULL,
  fecha_vencimiento DATE NOT NULL
);

CREATE TABLE IF NOT EXISTS Pagos (
  id_pago INT AUTO_INCREMENT PRIMARY KEY,
  id_credito INT NOT NULL,
  monto_recibido DECIMAL(15,2) NOT NULL,
  tipo_pago VARCHAR(80),
  capital_abonado DECIMAL(15,2) NOT NULL DEFAULT 0,
  interes_cobrado DECIMAL(15,2) NOT NULL DEFAULT 0,
  fecha_pago DATETIME NOT NULL,
  id_usuario_registro INT,
  id_cuenta INT,
  motivo_ingreso VARCHAR(60)
);

CREATE TABLE IF NOT EXISTS Gastos_Operativos (
  id_gasto INT AUTO_INCREMENT PRIMARY KEY,
  descripcion VARCHAR(255),
  monto DECIMAL(15,2) NOT NULL,
  fecha_gasto DATE,
  estado_pago VARCHAR(20),
  vendedor VARCHAR(120),
  id_credito INT,
  id_usuario_registro INT,
  tipo_gasto VARCHAR(80)
);

CREATE TABLE IF NOT EXISTS Deudas_Fondeo (
  id_deuda INT AUTO_INCREMENT PRIMARY KEY,
  prestamista VARCHAR(120) NOT NULL,
  monto_prestado DECIMAL(15,2) NOT NULL,
  monto_total_pagar DECIMAL(15,2) NOT NULL,
  saldo_pendiente DECIMAL(15,2) NOT NULL,
  fecha_prestamo DATE,
  id_usuario_registro INT,
  id_cuenta INT,
  motivo_ingreso VARCHAR(60)
);

CREATE TABLE IF NOT EXISTS Pagos_Deuda (
  id_pago_deuda INT AUTO_INCREMENT PRIMARY KEY,
  id_deuda INT NOT NULL,
  monto_pagado DECIMAL(15,2) NOT NULL,
  fecha_pago DATE,
  id_usuario_registro INT
);

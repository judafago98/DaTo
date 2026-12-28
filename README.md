# DaTo

Sistema de ventas a crédito, cartera, inventario y tesorería de DaTo.

En este repositorio conviven dos versiones:

| Versión | Dónde está | Estado |
|---|---|---|
| **Streamlit (actual)** | `app.py`, `requirements.txt`, `logo*.png` | En producción. No se toca. |
| **Go + Semantic UI (nueva)** | `cmd/`, `internal/`, `web/`, `sql/`, `tests/`, `deploy/` | Lista para probar. Todavía no está desplegada. |

La versión nueva está hecha para la **misma base de datos** (TiDB Cloud), pero las dos
versiones **no deben escribir en la misma base al tiempo**: la nueva se prueba contra una
copia y, el día del cambio, reemplaza a la de Streamlit (ver "Pasarla a producción").
Es un solo programa (`dato`) que lleva adentro las pantallas, los estilos y los scripts:
no necesita internet ni CDN para pintar.

## Qué trae la versión nueva

- Ingreso del equipo con usuario y clave (claves con bcrypt; las viejas en texto plano se
  convierten solas la primera vez que cada persona entra).
- Permisos por módulo según el rol. Historial, egresos, socios, reportes y configuración
  son solo para administradores.
- Panel Principal con la **caja oficial** (método del Panel) y, al lado, la suma de los
  bolsillos como control, mostrando la diferencia.
- Simulador, inventario, clientes, ventas (contado, crédito, separé, retoma, fondo externo),
  caja, cartera y mora, notificaciones por WhatsApp, anulaciones, egresos y comisiones,
  socios, control de lo que hay **por entregar al fondo**, reportes y usuarios.
- Portal de clientes con la cédula, que muestra sus créditos, su plan de pagos y la
  **llave de pago** vigente. La llave se cambia en Configuración y sale también en el
  mensaje de WhatsApp.
- Cada operación de dinero va en una transacción: o queda completa o no queda nada.
  Anular una venta o un pago devuelve la caja exactamente a como estaba.

## Probarla en tu computador

Necesitas Go 1.27 o superior y una base MySQL o MariaDB local **vacía** (no uses la real
para jugar).

```bash
cp .env.example .env          # y llena los valores; APP_ENV=dev, COOKIE_SECURE=0, DB_TLS=0
go run ./cmd/dato datos-demo  # crea tablas y datos de mentira; imprime el usuario y la clave
go run ./cmd/dato             # abre http://127.0.0.1:8000
```

`datos-demo` solo funciona con `APP_ENV=dev`, contra una base local y vacía. Se niega en
cualquier otro caso.

### Comandos del programa

| Comando | Qué hace |
|---|---|
| `dato` o `dato servir` | Arranca el servidor. No arranca si faltan cambios en la base. |
| `dato migrar --ver` | Muestra qué cambios haría en la base, **sin tocar nada**. |
| `dato migrar` | Aplica los cambios pendientes. Se puede repetir sin riesgo. |
| `dato crear-admin` | Crea un administrador; pide usuario, nombre y clave por teclado. |
| `dato datos-demo` | Carga datos de mentira (solo desarrollo). |

## Pruebas

```bash
# Paridad de fórmulas con la app actual: no necesita base de datos
go test ./internal/services/ -run Paridad

# Todo, incluidas las de integración y las de HTTP (necesitan una base de pruebas local)
export DATO_TEST_DB_NAME=dato_test DATO_TEST_DB_PORT=3306 DATO_TEST_DB_USER=root DATO_TEST_DB_PASSWORD=...
make probar
```

Las pruebas de integración **borran todas las tablas** de la base que se les indique. Por
eso se niegan a correr si el servidor no es local o si el nombre de la base no contiene
`test` o `prueba`.

Qué cubren:

- **Paridad** (`tests/paridad/`): 2.088 casos de cuota, 500 planes de pago y más de 3.000
  casos de imputación de pagos, cuotas restantes, meses y formato de pesos, generados con
  las fórmulas de `app.py`. Todos los valores redondeados
  (los que se guardan y se muestran) son idénticos. En la cuota sin redondear, 793 casos
  coinciden bit a bit y el resto difiere solo en el último decimal de la máquina, que
  desaparece al redondear.
- **Integración**: la caja queda exacta después de vender, cobrar y anular; seis ventas
  simultáneas del mismo equipo dejan pasar solo una; un pago no supera el paz y salvo ni
  se duplica; cada retoma sirve para una sola venta; los créditos del fondo no suman a la
  caja; las migraciones se pueden repetir.
- **HTTP**: sin sesión no se entra, CSRF, permisos por rol, límite de intentos, y que un
  cliente del portal solo ve lo suyo.

## Pasarla a producción (pendiente, con el servidor de Oracle)

1. Compilar: `make compilar-arm64` (Oracle Ampere) o `make compilar-amd64`.
2. Copiar el binario a `/opt/dato/dato` y crear `/opt/dato/.env` a partir de
   `.env.example`, con permisos `600`. Las claves de sesión se generan con
   `openssl rand -hex 32`. **La clave de la base va solo en ese archivo.**
3. Revisar los cambios de base con `dato migrar --ver` y aplicarlos con `dato migrar`.
   Las migraciones agregan tablas y columnas y amplían la columna de la clave; no borran
   ni cambian datos existentes.
4. Instalar `deploy/dato.service` (systemd) y `deploy/Caddyfile` (HTTPS automático).

En un servidor Ubuntu de Oracle, `deploy/instalar-oracle.sh` hace los pasos 2 y 4 de una vez
(usuario, carpetas, `.env` con las claves de sesión, systemd, Caddy y cortafuegos). No llena
los datos de la base, no migra y no arranca DaTo: eso se hace a mano después.

### Por qué no pueden trabajar las dos al tiempo sobre la base real

- Cuando alguien entra a la versión nueva, su clave se convierte a bcrypt y **ya no puede
  entrar a la de Streamlit**, que compara la clave en texto plano.
- La versión nueva anula marcando el registro (no lo borra). La de Streamlit no conoce
  esa marca y seguiría sumando los pagos y ventas anulados.
- La de Streamlit no llena las tablas nuevas (auditoría, entregas al fondo, patrimonio
  diario) ni respeta las reglas nuevas (retoma de un solo uso, tope del paz y salvo).

Por eso la prueba se hace contra una **copia** de la base, y el cambio es de un solo paso:
se apaga Streamlit, se migra y se enciende la versión nueva.

### Antes del primer `migrar` contra la base real

- `sql/schema_inferido.sql` es el esquema **deducido** leyendo `app.py`, y solo se usa en
  desarrollo y pruebas. Hay que compararlo con el real (`SHOW CREATE TABLE` de cada tabla)
  por si algún tipo o columna difiere.
- Sacar una copia de seguridad.
- Revisar los pagos antiguos a proveedor de mercancía que aparecen en Egresos: en la app
  vieja restaban de la caja dos veces el costo del inventario.

## Diferencias a propósito frente a la app de Streamlit

Las fórmulas financieras son las mismas. Estas reglas cambian porque así se decidió en el
plan de migración o porque lo anterior era un error:

- **Abono que reduce la cuota**: se conserva el número de cuotas que faltan y se recalcula
  la cuota sobre el saldo nuevo. La app vieja restaba una cuota de más en algunos casos.
- Un pago no puede superar el paz y salvo del día.
- Se puede anular un pago de cuota suelto (queda marcado con motivo, fecha y usuario; no
  se borra). Los pagos que nacen con la venta se anulan anulando la venta.
- Una sola regla de mora: la cuota sin pagar más antigua que ya venció.
- Cada equipo recibido en retoma sirve para una sola venta.
- Ya no existe el egreso "Pago a Proveedor de Mercancía"; los antiguos se listan para
  revisarlos.
- Retirar un equipo de bodega es una baja lógica: devuelve el costo al bolsillo y el IMEI
  se puede volver a ingresar.
- Las comisiones se reconocen por su tipo de gasto y no por el texto de la descripción.
- El Radar DIAN no cuenta los cruces de retoma como ingresos.
- La rentabilidad por inversor reparte el precio de venta en proporción al costo.
- Validaciones nuevas: el abono no supera el precio, el pago a un socio no supera lo que
  se le debe, claves de mínimo 8 caracteres, no se puede dejar el sistema sin
  administradores.
- El portal de clientes responde lo mismo si la cédula no existe o si no tiene créditos,
  y limita los intentos.

## Estructura

```
cmd/dato/            programa principal y comandos
internal/config/     lectura y validación del .env
internal/db/         conexión, transacciones y migraciones
internal/security/   sesiones, claves, límite de intentos
internal/services/   reglas del negocio (finanzas, ventas, pagos, tesorería, ...)
internal/handlers/   rutas y pantallas
web/templates/       pantallas (HTML)
web/static/          estilos, scripts, Semantic UI, Chart.js y fuentes (todo local)
sql/                 esquema deducido, solo para desarrollo
tests/paridad/       fórmulas de la app actual y casos de comparación
deploy/              systemd y Caddy
```

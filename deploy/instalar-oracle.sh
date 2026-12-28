#!/usr/bin/env bash
# Instala DaTo (versión Go) en un servidor Ubuntu de Oracle Cloud Always Free.
#
# Uso, desde la carpeta donde están este script y el binario:
#     sudo bash instalar-oracle.sh [ruta-del-binario] [dominio]
#
# - ruta-del-binario: por defecto ./dato-linux-arm64 (se genera con `make compilar-arm64`).
# - dominio: por defecto <IP-pública>.sslip.io, un nombre gratuito que apunta a la IP
#   del servidor y permite que Caddy saque el certificado HTTPS sin comprar dominio.
#
# Se puede repetir sin riesgo: actualiza el binario y conserva /opt/dato/.env.
# NO toca la base de datos: no llena las credenciales, no migra y no arranca DaTo.
set -euo pipefail

BINARIO="${1:-./dato-linux-arm64}"
DOMINIO="${2:-}"
DIR_SCRIPT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DESTINO=/opt/dato

if [[ $EUID -ne 0 ]]; then
	echo "Ejecuta este script con sudo." >&2
	exit 1
fi
if [[ ! -f "$BINARIO" ]]; then
	echo "No encuentro el binario en $BINARIO" >&2
	exit 1
fi

echo "==> Paquetes del sistema"
export DEBIAN_FRONTEND=noninteractive
apt-get update -y
apt-get install -y curl ca-certificates gnupg openssl debian-keyring debian-archive-keyring apt-transport-https

if ! command -v caddy >/dev/null 2>&1; then
	echo "==> Caddy (HTTPS automático)"
	curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/gpg.key' |
		gpg --dearmor --yes -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg
	curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt' \
		>/etc/apt/sources.list.d/caddy-stable.list
	chmod o+r /usr/share/keyrings/caddy-stable-archive-keyring.gpg /etc/apt/sources.list.d/caddy-stable.list
	apt-get update -y
	apt-get install -y caddy
fi

echo "==> Usuario y carpetas"
if ! id dato >/dev/null 2>&1; then
	useradd --system --home-dir "$DESTINO" --shell /usr/sbin/nologin dato
fi
install -d -o dato -g dato -m 750 "$DESTINO" "$DESTINO/logs"

echo "==> Binario"
install -o dato -g dato -m 750 "$BINARIO" "$DESTINO/dato.nuevo"
mv -f "$DESTINO/dato.nuevo" "$DESTINO/dato"

if [[ -z "$DOMINIO" ]]; then
	IP_PUBLICA="$(curl -4 -fsS --max-time 10 https://ifconfig.me || true)"
	if [[ ! "$IP_PUBLICA" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
		echo "No pude averiguar la IP pública. Pasa el dominio como segundo argumento." >&2
		exit 1
	fi
	DOMINIO="${IP_PUBLICA}.sslip.io"
fi

if [[ ! -f "$DESTINO/.env" ]]; then
	echo "==> Archivo de configuración nuevo en $DESTINO/.env"
	# Sin comentarios al final de las líneas: systemd los tomaría como parte del valor.
	cat >"$DESTINO/.env" <<EOF
APP_ENV=prod
HOST=127.0.0.1
PORT=8000
PUBLIC_BASE_URL=https://${DOMINIO}
TZ=America/Bogota
SESSION_KEY=$(openssl rand -hex 32)
CSRF_KEY=$(openssl rand -hex 32)
COOKIE_SECURE=1
SESSION_LIFETIME_MINUTES=480
PORTAL_SESSION_MINUTES=15
DB_HOST=
DB_PORT=4000
DB_USER=
DB_PASSWORD=
DB_NAME=
DB_TLS=1
DB_TLS_VERIFY=1
DB_TLS_CA=
DB_MAX_OPEN=5
DB_MAX_IDLE=2
CAPITAL_INICIAL=102080000
TASAS_PERMITIDAS=0,1,2,3,4,5
RATELIMIT_LOGIN=5/15m
RATELIMIT_PORTAL=10/15m
TRUSTED_PROXY=127.0.0.1
LOG_DIR=logs
LOG_LEVEL=info
LOG_MAX_MB=5
LOG_BACKUPS=5
EOF
else
	echo "==> Se conserva el $DESTINO/.env que ya existía"
fi
chown dato:dato "$DESTINO/.env"
chmod 600 "$DESTINO/.env"

echo "==> Servicio de systemd (queda instalado, sin arrancar)"
install -m 644 "$DIR_SCRIPT/dato.service" /etc/systemd/system/dato.service
systemctl daemon-reload

echo "==> Caddy para https://${DOMINIO}"
install -d -o caddy -g caddy -m 750 /var/log/caddy
cat >/etc/caddy/Caddyfile <<EOF
${DOMINIO} {
	encode zstd gzip
	reverse_proxy 127.0.0.1:8000
	log {
		output file /var/log/caddy/dato.log {
			roll_size 5mb
			roll_keep 5
		}
	}
}
EOF
systemctl enable caddy
systemctl restart caddy

echo "==> Puertos 80 y 443 en el cortafuegos del servidor"
# Las imágenes de Ubuntu de Oracle traen una regla que rechaza todo lo que no sea SSH.
# Las reglas nuevas van antes de ese rechazo.
for PUERTO in 80 443; do
	if ! iptables -C INPUT -p tcp --dport "$PUERTO" -m state --state NEW -j ACCEPT 2>/dev/null; then
		POS="$(iptables -L INPUT --line-numbers -n | awk '$2=="REJECT"{print $1; exit}')"
		if [[ -n "$POS" ]]; then
			iptables -I INPUT "$POS" -p tcp --dport "$PUERTO" -m state --state NEW -j ACCEPT
		else
			iptables -A INPUT -p tcp --dport "$PUERTO" -m state --state NEW -j ACCEPT
		fi
	fi
done
if command -v netfilter-persistent >/dev/null 2>&1; then
	netfilter-persistent save
else
	echo "   Aviso: no está netfilter-persistent; las reglas se pierden al reiniciar." >&2
fi

cat <<EOF

Listo. Falta, en este orden:
  1. Abrir los puertos 80 y 443 en la consola de Oracle (lista de seguridad de la subred).
  2. Poner los datos de la COPIA de la base en $DESTINO/.env (DB_HOST, DB_USER, DB_PASSWORD, DB_NAME):
         sudo nano $DESTINO/.env
  3. Ver qué cambiaría en la base, sin tocar nada:
         cd $DESTINO && sudo -u dato ./dato migrar --ver
  4. Aplicar los cambios y arrancar:
         cd $DESTINO && sudo -u dato ./dato migrar
         sudo systemctl enable --now dato
  5. Abrir https://${DOMINIO}
EOF

#!/usr/bin/env bash
# Puts EZMonin behind the host nginx with HTTPS. Run once as: sudo bash ~/ezmonin-deploy/src/deploy/install.sh
# Touches only the ezmonin nginx site and its certificate. The DNS record must point here first.
# The domain is not in the repository: ~/ezmonin-deploy/site holds one line, EZMONIN_DOMAIN=<domain>.
# docker compose reads the same file: docker compose --env-file ~/ezmonin-deploy/site -f deploy/compose.yml up -d
set -euo pipefail
SRC="$(dirname "$(readlink -f "$0")")"
SITE="$SRC/../../site"
DOMAIN="$(sed -n 's/^EZMONIN_DOMAIN=//p' "$SITE" 2>/dev/null || true)"
if ! [[ "$DOMAIN" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ ]]; then
  echo "Write EZMONIN_DOMAIN=<domain> in $SITE first." >&2
  exit 1
fi

if [ ! -f /etc/nginx/sites-available/ezmonin ]; then
  sed "s/__DOMAIN__/$DOMAIN/" "$SRC/ezmonin.nginx" > /tmp/ezmonin.nginx
  install -o root -g root -m 644 /tmp/ezmonin.nginx /etc/nginx/sites-available/ezmonin
  rm /tmp/ezmonin.nginx
  ln -s /etc/nginx/sites-available/ezmonin /etc/nginx/sites-enabled/ezmonin
fi
nginx -t
systemctl reload nginx

certbot --nginx -d "$DOMAIN" --redirect --non-interactive --keep-until-expiring
nginx -t
systemctl reload nginx

echo "health: $(curl -s -o /dev/null -w '%{http_code}' "https://$DOMAIN/api/health")"

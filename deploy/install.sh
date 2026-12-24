#!/usr/bin/env bash
# Puts EZMonin behind the host nginx with HTTPS. Run once as: sudo bash ~/ezmonin-deploy/src/deploy/install.sh
# Touches only the ezmonin nginx site and its certificate. The DNS record must point here first.
set -euo pipefail
SRC="$(dirname "$(readlink -f "$0")")"
DOMAIN=ezmonin.sientechauto.my.id

if [ ! -f /etc/nginx/sites-available/ezmonin ]; then
  install -o root -g root -m 644 "$SRC/ezmonin.nginx" /etc/nginx/sites-available/ezmonin
  ln -s /etc/nginx/sites-available/ezmonin /etc/nginx/sites-enabled/ezmonin
fi
nginx -t
systemctl reload nginx

certbot --nginx -d "$DOMAIN" --redirect --non-interactive --keep-until-expiring
nginx -t
systemctl reload nginx

echo "health: $(curl -s -o /dev/null -w '%{http_code}' "https://$DOMAIN/api/health")"

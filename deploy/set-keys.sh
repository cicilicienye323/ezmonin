#!/usr/bin/env bash
# Stores the EZMonin sandbox keys on the server. Run as: bash ~/ezmonin-deploy/src/deploy/set-keys.sh
# Keys are typed here, hidden, and go only into two files in ~/ezmonin-deploy readable by this user.
# The database password is made once and kept, because the database volume was created with it.
set -euo pipefail
dir="$HOME/ezmonin-deploy"
umask 077

if [ ! -f "$dir/db.env" ]; then
  printf 'POSTGRES_PASSWORD=%s\n' "$(openssl rand -hex 24)" > "$dir/db.env"
fi
pw=$(sed -n 's/^POSTGRES_PASSWORD=//p' "$dir/db.env")

# ask NAME PREFIX: reads one hidden value that must start with PREFIX.
ask() {
  local value
  read -rsp "$1: " value
  echo >&2
  local ok=no prefix
  for prefix in $2; do
    case "$value" in "$prefix"*) ok=yes ;; esac
  done
  if [ -n "$2" ] && [ "$ok" = no ]; then
    echo "$1 must start with one of: $2. Nothing written" >&2; exit 1
  fi
  case "$value" in
    "" | *[!A-Za-z0-9_-]*) echo "$1 is empty or has unexpected characters, nothing written" >&2; exit 1 ;;
  esac
  printf '%s' "$value"
}

stripe_key=$(ask STRIPE_SECRET_KEY "sk_test_ rk_test_")
stripe_hook=$(ask STRIPE_WEBHOOK_SECRET whsec_)
xendit_key=$(ask XENDIT_SECRET_KEY xnd_development_)
xendit_token=$(ask XENDIT_CALLBACK_TOKEN "")

out="$dir/ezmonin.env"
{
  printf 'DATABASE_URL=postgres://ezmonin:%s@postgres:5432/ezmonin\n' "$pw"
  printf 'STRIPE_SECRET_KEY=%s\n' "$stripe_key"
  printf 'STRIPE_WEBHOOK_SECRET=%s\n' "$stripe_hook"
  printf 'XENDIT_SECRET_KEY=%s\n' "$xendit_key"
  printf 'XENDIT_CALLBACK_TOKEN=%s\n' "$xendit_token"
} > "$out"
chmod 600 "$out" "$dir/db.env"
echo "written: $out ($(stat -c '%a' "$out"), $(wc -l < "$out") lines) and $dir/db.env ($(stat -c '%a' "$dir/db.env"))"

#!/bin/sh
# Renders the console configuration from RUPTURA_BACKEND_URL, unless a
# default.conf is mounted, as the Helm chart does, then runs nginx.
set -eu
mkdir -p /tmp/nginx/conf.d
if [ -e /etc/nginx/conf.d/default.conf ]; then
  echo "ruptura: using the mounted /etc/nginx/conf.d/default.conf"
else
  backend=$(printf '%s' "${RUPTURA_BACKEND_URL}" | sed 's/[\\&|]/\\&/g')
  sed "s|\${RUPTURA_BACKEND_URL}|${backend}|g" /etc/nginx/ruptura/default.conf.template > /tmp/nginx/conf.d/default.conf
  echo "ruptura: console proxies /api/ to ${RUPTURA_BACKEND_URL}"
fi

# nginx refuses to start when the name of the engine does not resolve, as after
# a restart of the node, before the DNS is up. Wait for that only: nginx itself
# reports any other error, and this one after the wait.
wait_seconds=60
trap 'exit 0' TERM INT QUIT
end=$(($(date +%s) + wait_seconds))
waiting=""
while [ "$(date +%s)" -lt "$end" ]; do
  case "$(nginx -t -e stderr -c /etc/nginx/nginx.conf 2>&1)" in
    *"host not found in upstream"*) ;;
    *) break ;;
  esac
  [ -n "$waiting" ] || echo "ruptura: the name of the engine does not resolve yet, waiting up to ${wait_seconds} s"
  waiting=yes
  sleep 1
done

# -e sends the startup log to stderr, before the configuration is read.
exec nginx -e stderr -c /etc/nginx/nginx.conf -g 'daemon off;'

#!/bin/sh
set -eu

bin=/usr/local/bin/pastebin
prev=/usr/local/bin/pastebin.prev
svc=/etc/systemd/system/pastebin.service
svc_prev=/etc/systemd/system/pastebin.service.prev

if [ -f "$bin" ]; then
  sudo cp -f "$bin" "$prev"
fi
if [ -f "$svc" ]; then
  sudo cp -f "$svc" "$svc_prev"
fi

sudo install -m 755 /tmp/pastebin "$bin"
sudo install -m 644 /tmp/pastebin.service "$svc"
sudo systemctl daemon-reload
sudo systemctl enable pastebin
sudo systemctl restart pastebin

i=0
while [ "$i" -lt 20 ]; do
  if curl -fsS http://127.0.0.1:8001/health >/dev/null; then
    curl -fsS http://127.0.0.1:8001/health
    echo
    sudo rm -f "$prev" "$svc_prev"
    exit 0
  fi
  i=$((i + 1))
  sleep 0.5
done

echo "pastebin did not become healthy" >&2
sudo systemctl status pastebin --no-pager >&2 || true
sudo journalctl -u pastebin -n 40 --no-pager >&2 || true

if [ -f "$prev" ]; then
  echo "rolling back to previous binary" >&2
  sudo install -m 755 "$prev" "$bin"
  if [ -f "$svc_prev" ]; then
    sudo install -m 644 "$svc_prev" "$svc"
    sudo systemctl daemon-reload
  fi
  sudo systemctl restart pastebin || true
fi
exit 1

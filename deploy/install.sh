#!/bin/sh
set -eu

sudo install -m 755 /tmp/pastebin /usr/local/bin/pastebin
sudo install -m 644 /tmp/pastebin.service /etc/systemd/system/pastebin.service
sudo systemctl daemon-reload
sudo systemctl enable pastebin
sudo systemctl restart pastebin

i=0
while [ "$i" -lt 20 ]; do
  if curl -fsS http://127.0.0.1:8001/health >/dev/null; then
    curl -fsS http://127.0.0.1:8001/health
    echo
    exit 0
  fi
  i=$((i + 1))
  sleep 0.5
done

echo "pastebin did not become healthy" >&2
sudo systemctl status pastebin --no-pager >&2 || true
sudo journalctl -u pastebin -n 40 --no-pager >&2 || true
exit 1

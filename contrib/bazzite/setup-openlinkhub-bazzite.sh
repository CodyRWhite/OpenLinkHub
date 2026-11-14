#!/bin/bash
# Install / upgrade OpenLinkHub (our fork) on Bazzite (Fedora atomic).
#
# Usage:  sudo contrib/bazzite/setup-openlinkhub-bazzite.sh [binary]
#   binary   path to the built OpenLinkHub executable
#            (default: <project>/staging/OpenLinkHub, i.e. ../../../staging/OpenLinkHub from this script)
#   BACKUP=<dir>  env var: old install to seed config.json and database/ from
#            (default: <project>/backups/openlinkhub-87e5e96-2026-11-08)
#
# web/, static/, reference data in database/ and 99-openlinkhub.rules come from this repo
# checkout. config.json and database/ (profiles, RGB) are seeded from the backup only if
# /opt/OpenLinkHub does not already have them; live settings are never overwritten.
# Safe to re-run: the previous binary is kept as OpenLinkHub.prev.
set -euo pipefail
[ "$(id -u)" -eq 0 ] || { echo "Run with sudo." >&2; exit 1; }

SELF="$(readlink -f "${BASH_SOURCE[0]}")"
REPO="$(cd "$(dirname "$SELF")/../.." && pwd)"      # OpenLinkHub source tree
PROJECT="$(cd "$REPO/.." && pwd)"                    # Fans-and-LEDs project folder
BIN="${1:-$PROJECT/staging/OpenLinkHub}"
BACKUP="${BACKUP:-$PROJECT/backups/openlinkhub-87e5e96-2026-11-08}"
DEST=/opt/OpenLinkHub            # /opt -> /var/opt on Bazzite: writable and persistent
USERNAME=openlinkhub

[ -f "$BIN" ] || { echo "Binary not found: $BIN (build it first, or pass the path)" >&2; exit 1; }
[ -d "$REPO/web" ] && [ -d "$REPO/static" ] && [ -f "$REPO/99-openlinkhub.rules" ] || { echo "Repo tree incomplete: $REPO" >&2; exit 1; }
if [ ! -f "$DEST/config.json" ] || [ ! -d "$DEST/database/profiles" ]; then
  [ -d "$BACKUP" ] || echo "Note: backup dir $BACKUP not found; config/profiles will start from defaults."
fi

# 1. Service user and groups. On Fedora atomic "input" lives in /usr/lib/group, which
#    usermod can't edit, so copy its line into /etc/group first.
grep -q '^input:' /etc/group || grep '^input:' /usr/lib/group >> /etc/group
getent group i2c >/dev/null || groupadd --system i2c
getent group $USERNAME >/dev/null || groupadd --system $USERNAME
id $USERNAME >/dev/null 2>&1 || useradd --system -g $USERNAME -d "$DEST" -M -s /usr/sbin/nologin $USERNAME
usermod -aG input,i2c $USERNAME

# 2. Install files (same layout as upstream install.sh: /opt/OpenLinkHub/{OpenLinkHub,web,static,database,config.json,99-openlinkhub.rules}).
systemctl stop OpenLinkHub 2>/dev/null || true
install -d "$DEST" "$DEST/database"
[ -e "$DEST/OpenLinkHub" ] && cp -a "$DEST/OpenLinkHub" "$DEST/OpenLinkHub.prev"
install -m 755 "$BIN" "$DEST/OpenLinkHub"
[ -d "$DEST/web" ] && { rm -rf "$DEST/web.prev"; cp -a "$DEST/web" "$DEST/web.prev"; }
[ -d "$DEST/static" ] && { rm -rf "$DEST/static.prev"; cp -a "$DEST/static" "$DEST/static.prev"; }
install -d "$DEST/web" "$DEST/static"
cp -r "$REPO"/web/. "$DEST/web/"
cp -r "$REPO"/static/. "$DEST/static/"
install -m 644 "$REPO/99-openlinkhub.rules" "$DEST/99-openlinkhub.rules"

# 2b. database/: if the live install has no profiles yet, seed from repo reference data,
#     then overlay the backup (profiles, rgb, scheduler...). Otherwise only refresh the
#     shipped reference dirs (never profiles/, rgb/, motherboard/, scheduler.json, ...).
if [ ! -d "$DEST/database/profiles" ]; then
  cp -r "$REPO"/database/. "$DEST/database/"
  [ -d "$BACKUP/database" ] && cp -a "$BACKUP"/database/. "$DEST/database/"
else
  for d in applications apps external keyboard language xeneon; do
    [ -d "$REPO/database/$d" ] && { install -d "$DEST/database/$d"; cp -r "$REPO/database/$d"/. "$DEST/database/$d/"; }
  done
fi
if [ ! -f "$DEST/config.json" ] && [ -f "$BACKUP/config.json" ]; then
  install -m 644 "$BACKUP/config.json" "$DEST/config.json"
  echo "Seeded config.json from backup."
fi
chown -R $USERNAME:$USERNAME "$DEST"
restorecon -R "$DEST" 2>/dev/null || true

# 3. systemd unit.
cat > /etc/systemd/system/OpenLinkHub.service <<'UNIT'
[Unit]
Description=Open source interface for iCUE LINK System Hub, Corsair AIOs and Hubs
After=sleep.target
StartLimitIntervalSec=60
StartLimitBurst=5

[Service]
User=openlinkhub
Group=openlinkhub
WorkingDirectory=/opt/OpenLinkHub
ExecStart=/opt/OpenLinkHub/OpenLinkHub
ExecReload=/bin/kill -s HUP $MAINPID
RestartSec=10
Restart=always

[Install]
WantedBy=multi-user.target
UNIT

# 4. udev rules: Corsair/Aura USB, i2c and uinput access (from the repo), plus nct6798 pwm group write.
rm -f /etc/udev/rules.d/99-corsair*.rules
install -Dm644 "$REPO/99-openlinkhub.rules" /etc/udev/rules.d/99-openlinkhub.rules
cat > /etc/udev/rules.d/99-motherboard-pwm.rules <<'RULE'
SUBSYSTEM=="hwmon", KERNEL=="hwmon*", ATTR{name}=="nct6798", RUN+="/bin/sh -c 'chgrp -h openlinkhub /sys%p/pwm* 2>/dev/null || true; chmod g+rw /sys%p/pwm* 2>/dev/null || true'"
RULE

# 5. Kernel modules: motherboard fan driver + i2c device nodes (GPU/Aura RGB) at boot, and
#    keep corsair_psu off the HX1000i (it fights OpenLinkHub for the PSU).
printf 'nct6775\ni2c-dev\n' > /etc/modules-load.d/openlinkhub.conf
echo "blacklist corsair_psu" > /etc/modprobe.d/corsair-psu-blacklist.conf

# 6. Apply now, without a reboot.
modprobe -r corsair_psu 2>/dev/null || true
modprobe nct6775 || echo "WARNING: nct6775 failed to load. If the kernel log says 'ACPI resource conflict', add kernel arg acpi_enforce_resources=lax (rpm-ostree kargs --append=acpi_enforce_resources=lax)." >&2
modprobe i2c-dev || true
udevadm control --reload-rules
udevadm trigger
udevadm settle
systemctl daemon-reload
systemctl enable OpenLinkHub
systemctl restart OpenLinkHub
sleep 3
systemctl --no-pager --lines=15 status OpenLinkHub || true
echo "Done. Dashboard: http://127.0.0.1:27003"

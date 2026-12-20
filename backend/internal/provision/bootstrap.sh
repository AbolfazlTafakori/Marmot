# Embedded by the Linux controller. stdin carries only the binary or TOML.
set -eu
umask 077
dir=/opt/marmot-fleet
unit=/etc/systemd/system/marmot-fleet.service
run='@RUN@'
op='@OP@'
test "$(id -u)" = 0
test -d /run/systemd/system
exec 9>/run/marmot-fleet.lock
flock -w 8 9
empty_host() {
    for name in "$dir" "$unit" "$unit.d" /etc/marmot /usr/local/bin/marmot /var/lib/marmot; do
        test ! -e "$name" && test ! -L "$name" || return 1
    done
    for name in marmot.service marmot-fleet.service; do
        test "$(systemctl show -p LoadState --value "$name")" = not-found || return 1
    done
    for tool in install sha256sum systemctl openssl; do command -v "$tool" >/dev/null; done
}
case "$op" in
check) empty_host; exit 0 ;;
prepare)
    empty_host
    mkdir -m 755 "$dir"
    printf '%s\n' "$run" >"$dir/attempt"
    cat >"$dir/marmot"
    printf '%s  %s\n' '@SHA@' "$dir/marmot" | sha256sum -c - >/dev/null
    chmod 755 "$dir/marmot"
    "$dir/marmot" keygen -out "$dir/identity.key"
    exit 0 ;;
rollback)
    if [ ! -e "$dir" ]; then exit 0; fi
    test "$(cat "$dir/attempt")" = "$run"
    if [ -e "$unit" ]; then
        test "$unit" -ef "$unit.$run" || exit 1
        systemctl disable --now marmot-fleet.service
        rm -- "$unit"
        systemctl daemon-reload
    fi
    rm -f -- "$unit.$run"
    # Keep keys and any state for manual recovery. Never remove a data tree.
    mv -T "$dir" "$dir.failed-$run"
    exit 0 ;;
esac
test "$(cat "$dir/attempt")" = "$run"
cd "$dir"
case "$op" in
assets)
    cat >assets.tar
    tar -tf assets.tar >/dev/null ;;
configure)
    cat >node.toml
    ./marmot check -config node.toml >/dev/null
    openssl rand -hex 24 >initial.password
    cat >init <<'INIT'
#!/bin/sh
set -eu
umask 077
if [ -f "$CREDENTIALS_DIRECTORY/assets.tar" ]; then
    mkdir -p -m 700 fleet
    tar --no-same-owner -xf "$CREDENTIALS_DIRECTORY/assets.tar" -C fleet
fi
if [ ! -f node.toml ]; then
    install -m 600 "$CREDENTIALS_DIRECTORY/node.toml" node.toml
fi
if [ ! -f identity.key ]; then
    install -m 600 "$CREDENTIALS_DIRECTORY/identity.key" identity.key
fi
if [ ! -e .initialized ]; then
    /opt/marmot-fleet/marmot admin create -config node.toml -username owner -must-change <"$CREDENTIALS_DIRECTORY/initial.password"
    touch .initialized
fi
INIT
    chmod 755 init
    cat >service <<'UNIT'
[Unit]
Description=Marmot fleet node
After=network-online.target
Wants=network-online.target
[Service]
DynamicUser=yes
StateDirectory=marmot-@RUN@
StateDirectoryMode=0700
WorkingDirectory=/var/lib/marmot-@RUN@
LoadCredential=node.toml:/opt/marmot-fleet/node.toml
LoadCredential=identity.key:/opt/marmot-fleet/identity.key
LoadCredential=initial.password:/opt/marmot-fleet/initial.password
Environment=MARMOT_FLEET_URL=@URL@
ExecStartPre=/opt/marmot-fleet/init
ExecStart=/opt/marmot-fleet/marmot run -config node.toml
Restart=on-failure
RestartSec=3
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
NoNewPrivileges=true
UMask=0077
LimitNOFILE=131072
[Install]
WantedBy=multi-user.target
UNIT
    if [ -f assets.tar ]; then
        printf '%s\n' '[Service]' 'LoadCredential=assets.tar:/opt/marmot-fleet/assets.tar' >>service
        if tar -tf assets.tar | grep -qx units; then
            units=$(tar -xOf assets.tar units)
            case "$units" in *[!a-zA-Z0-9@_\ -]*|'') exit 1 ;; esac
            printf '%s\n' 'Environment=MARMOT_FLEET_PROFILES=1' "Environment=\"MARMOT_MANAGED_UNITS=$units\"" "Environment=\"MARMOT_NATIVE_UNITS=$units\"" >>service
            if tar -tf assets.tar | grep -qx admin; then
                printf '%s\n' 'AmbientCapabilities=CAP_NET_ADMIN' 'CapabilityBoundingSet=CAP_NET_ADMIN' 'DevicePolicy=closed' 'DeviceAllow=/dev/net/tun rw' >>service
            fi
            case "$units" in *marmot-openvpn*) test -x /usr/sbin/openvpn ;; esac
        fi
    fi
    chmod 644 service ;;
start)
    # Exclusive publication on the systemd filesystem. Installations with
    # separate /opt and /etc mounts use a staged file under /etc instead.
    test ! -e "$unit.d"
    (set -C; cat service >"$unit.$run")
    chmod 644 "$unit.$run"
    ln "$unit.$run" "$unit"
    systemctl daemon-reload
    systemctl enable --now marmot-fleet.service
    for i in 1 2 3 4 5 6 7 8 9 10; do
        if systemctl is-active --quiet marmot-fleet.service && ./marmot health -config node.toml >/dev/null 2>&1; then exit 0; fi
        sleep 1
    done
    exit 1 ;;
*) exit 2 ;;
esac

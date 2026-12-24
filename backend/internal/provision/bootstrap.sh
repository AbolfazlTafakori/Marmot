# Embedded by the Linux controller. stdin carries a binary, generated assets or TOML.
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
append_profiles() {
    if [ -f assets.tar ]; then
        printf '%s\n' '[Service]' 'LoadCredential=assets.tar:/opt/marmot-fleet/assets.tar' >>service
        if tar -tf assets.tar | grep -x units >/dev/null; then
            units=$(tar -xOf assets.tar units)
            case "$units" in *[!a-zA-Z0-9@_\ -]*|'') exit 1 ;; esac
            printf '%s\n' 'Environment=MARMOT_FLEET_PROFILES=1' "Environment=\"MARMOT_MANAGED_UNITS=$units\"" "Environment=\"MARMOT_NATIVE_UNITS=$units\"" >>service
            if tar -tf assets.tar | grep -x admin >/dev/null; then
                printf '%s\n' 'AmbientCapabilities=CAP_NET_ADMIN' 'CapabilityBoundingSet=CAP_NET_ADMIN' 'DevicePolicy=closed' 'DeviceAllow=/dev/net/tun rw' >>service
            fi
            case "$units" in *marmot-openvpn*) test -x /usr/sbin/openvpn ;; esac
        fi
        if tar -tf assets.tar | grep -x raw >/dev/null; then
            printf '%s\n' 'AmbientCapabilities=CAP_NET_ADMIN CAP_NET_RAW' 'CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_RAW' >>service
        fi
    fi
}
empty_host() {
    for name in "$dir" "$unit" "$unit.d" /etc/marmot /usr/local/bin/marmot /var/lib/marmot; do
        test ! -e "$name" && test ! -L "$name" || return 1
    done
    for name in marmot.service marmot-fleet.service; do
        test "$(systemctl show -p LoadState --value "$name")" = not-found || return 1
    done
    for tool in install sha256sum systemctl openssl tar; do command -v "$tool" >/dev/null; done
}
healthy() {
    remaining=$1
    while [ "$remaining" -gt 0 ]; do
        remaining=$((remaining - 1))
        if systemctl is-active --quiet marmot-fleet.service && ./marmot health -config node.toml >/dev/null 2>&1; then return 0; fi
        sleep 1
    done
    return 1
}
case "$op" in
receive-gen|end-handoff|pause-gen|resume-gen|probe-members|detach|reattach|probe-gen|load-gen|warm-gen|check-gen|switch-gen|finish-gen|revert-gen|inspect|replace|restore|expiry|stage-cert|activate-cert|restore-cert)
    install_id='@INSTALL@'
    old='@OLD@'
    target='@TARGET@'
    archive="$dir.detached-$run"
    if test "$op" = detach && test -d "$archive"; then
        test "$(cat "$archive/attempt")" = "$install_id"
        test -f "$archive/detach-$run"
        exit 0
    fi
    if test "$op" = reattach && test -d "$archive"; then
        test ! -e "$dir"
        test "$(cat "$archive/attempt")" = "$install_id"
        mv -T "$archive" "$dir"
    fi
    test "$(cat "$dir/attempt")" = "$install_id"
    if test "$op" = reattach && test -f "$dir/detach-$run"; then
        if test ! -e "$unit"; then ln "$unit.$install_id" "$unit"; fi
        test "$unit" -ef "$unit.$install_id"
        cd "$dir"
        systemctl daemon-reload
        systemctl enable --now marmot-fleet.service
        healthy 20
        rm -- "detach-$run"
        exit 0
    fi
    if test "$op" = detach && test -f "$dir/detach-$run" && ! test -e "$unit"; then
        systemctl daemon-reload
        mv -T "$dir" "$archive"
        exit 0
    fi
    test "$unit" -ef "$unit.$install_id"
    cd "$dir"
    state="/var/lib/private/marmot-$install_id"
    saved="$state.before-$run"
    backup="previous-$run"
    marker="switch-$run"
    matches() { printf '%s  %s\n' "$1" "$2" | sha256sum -c - >/dev/null; }
    reserve_idle() {
        # The running core owns the decision. A timed-out or unsupported
        # drain must never fall through to a forced service restart.
        if test -f current; then
            gen idle "$(cat current)" || exit 75
        else
            ./marmot drain "$state" >/dev/null || exit 75
        fi
    }
    next="next-$run"
    gen() { GOMAXPROCS=1 nice -n 10 ./marmot generation "$state" "$1" "$2"; }
    case "$op" in
    receive-gen)
        gen receive "$run"
        exit 0 ;;
    end-handoff)
        gen end-handoff "$run"
        exit 0 ;;
    probe-members)
        if test '@HANDOFF@' = yes; then gen supports-handoff "$(cat current)" || exit 76; fi
        if test '@LAYOUT@' = dynamic; then gen supports-layout "$(cat current)" || exit 76; fi
        gen supports-members "$(cat current)" || exit 76
        exit 0 ;;
    pause-gen)
        gen finish "$(cat current)"
        (set -C; printf '%s' "$run" >"retiring-$run")
        ln "retiring-$run" retiring
        if test '@REDIRECT@' = yes; then
            gen redirect "$run"
        else
            gen pause-members "$(cat current)"
        fi
        exit 0 ;;
    resume-gen)
        if test -f retiring; then
            test "$(cat retiring)" = "$run"
            rm -- retiring
        fi
        if test '@HANDOFF@' = yes; then gen end-handoff "$run"; fi
        gen resume-members "$(cat current)"
        rm -f -- "retiring-$run"
        exit 0 ;;
    detach)
        if test '@ACTION@' = members; then test "$(cat retiring)" = "$run"; fi
        matches "$old" marmot
        test ! -e "$archive"
        test ! -e "$unit.d"
        if ! test -f "detach-$run" || systemctl is-active --quiet marmot-fleet.service; then
            if test '@REDIRECT@' = yes; then gen commit-handoff "$run"; fi
            reserve_idle
        fi
        touch "detach-$run"
        systemctl disable --now marmot-fleet.service
        if test '@REDIRECT@' = yes; then rm -f -- "$state/.entry-handoff"; fi
        rm -- "$unit"
        systemctl daemon-reload
        mv -T "$dir" "$archive"
        exit 0 ;;
    reattach) exit 0 ;;
    probe-gen)
        matches "$old" marmot
        systemctl is-active --quiet marmot-fleet.service
        if test -f current; then
            test -S "$state/.generation"
            gen inventory "$(cat current)" 2>/dev/null || gen slots "$(cat current)" 2>/dev/null || echo live
        else
            echo classic
        fi
        exit 0 ;;
    load-gen)
        matches "$old" marmot
        gen finish "$(cat current)"
        mkdir -m 700 "$next"
        ln current "$next/previous"
        ln marmot "$next/binary"
        ln node.toml "$next/config"
        if test -f assets.tar; then ln assets.tar "$next/assets"; fi
        if test "$old" = "$target"; then
            ln marmot "candidate-$run"
        else
            (set -C; cat >"candidate-$run")
        fi
        matches "$target" "candidate-$run"
        chmod 755 "candidate-$run"
        "./candidate-$run" generation supported
        exit 0 ;;
    warm-gen)
        matches "$target" "candidate-$run"
        tar --no-same-owner -xf - -C "$next"
        "./candidate-$run" check -config "$next/node.toml" >/dev/null
        gen @ACTION@ "$run" || exit 75
        exit 0 ;;
    check-gen)
        for _ in $(seq 1 24); do
            if gen check "$run" 2>/dev/null; then exit 0; fi
            sleep 1
        done
        exit 1 ;;
    switch-gen)
        matches "$old" marmot
        matches "$target" "candidate-$run"
        test current -ef "$next/previous"
        touch "$next/switch"
        if ! test marmot -ef "candidate-$run"; then mv -Tf "candidate-$run" marmot; fi
        mv -Tf "$next/node.toml" node.toml
        if test -f "$next/assets.tar"; then mv -Tf "$next/assets.tar" assets.tar; fi
        printf '%s' "$run" >"$next/id"
        chmod 644 "$next/id"
        mv -Tf "$next/id" current
        gen switch "$run"
        healthy 20
        exit 0 ;;
    finish-gen)
        test "$(cat current)" = "$run"
        gen finish "$run"
        rm -f -- "candidate-$run"
        exit 0 ;;
    revert-gen)
        if test '@HANDOFF@' = yes; then gen end-handoff "$run"; fi
        if test -f "$next/switch"; then
            matches "$old" "$next/binary"
            for pair in binary:marmot config:node.toml assets:assets.tar previous:current; do
                source="$next/${pair%:*}"
                dest="${pair#*:}"
                if test -f "$source" && ! test "$source" -ef "$dest"; then
                    rm -f -- "$next/revert"
                    ln "$source" "$next/revert"
                    mv -Tf "$next/revert" "$dest"
                fi
            done
            gen recover "$(cat current)"
            healthy 20
            rm -- "$next/switch"
        fi
        matches "$old" marmot
        gen discard "$run"
        rm -f -- "candidate-$run" "$next/node.toml" "$next/assets.tar"
        exit 0 ;;
    esac
    renewal="cert-$run"
    case "$op" in
    expiry)
        matches "$old" marmot
        files=$(tar -tf assets.tar | grep -E '(^|/)(cert|ca|peer)\.pem$')
        test -n "$files"
        for file in $files; do
            if ! tar -xOf assets.tar "$file" | openssl x509 -noout -checkend @WINDOW@ >/dev/null; then
                echo due
                exit 0
            fi
        done
        echo valid
        exit 0 ;;
    stage-cert)
        if test -f current; then
            test -S "$state/.generation"
        else
            test -S "$state/.fleet-maintenance"
        fi
        matches "$old" marmot
        test -f "$state/node.toml" && test ! -L "$state/node.toml" || exit 1
        test -f current || cmp -s node.toml "$state/node.toml"
        mkdir -m 700 "$renewal"
        tar --no-same-owner -xf - -C "$renewal"
        ./marmot check -config "$renewal/node.toml" >/dev/null
        test ! -e "$unit.d"
        cp "$unit" "$renewal/old.service"
        (
            cd "$renewal"
            sed '/^WantedBy=multi-user.target$/q' old.service >service
            grep -qx 'WantedBy=multi-user.target' service
            append_profiles
            if test -f ../current; then
                printf '%s\n' '[Service]' 'Environment=MARMOT_GENERATION=supervise' >>service
            fi
        )
        ln node.toml "$renewal/old.toml"
        if test -f assets.tar; then
            ln assets.tar "$renewal/old.tar"
        fi
        exit 0 ;;
    activate-cert)
        matches "$old" marmot
        test node.toml -ef "$renewal/old.toml"
        cmp -s "$unit" "$renewal/old.service"
        test -f current || cmp -s node.toml "$state/node.toml"
        reserve_idle
        touch "$renewal/switch"
        systemctl stop marmot-fleet.service
        test -f current || cmp -s node.toml "$state/node.toml"
        touch "$renewal/changed"
        mv -Tf "$renewal/node.toml" node.toml
        if test -f "$renewal/assets.tar"; then mv -Tf "$renewal/assets.tar" assets.tar; else rm -f -- assets.tar "$state/assets.tar"; fi
        if ! cmp -s "$renewal/service" "$unit"; then
            cat "$renewal/service" >"$unit"
            systemctl daemon-reload
        fi
        rm -- "$state/node.toml"
        systemctl start marmot-fleet.service
        healthy 20
        exit 0 ;;
    restore-cert)
        if test -f "$renewal/switch"; then
            matches "$old" marmot
            if systemctl is-active --quiet marmot-fleet.service; then reserve_idle; fi
            systemctl stop marmot-fleet.service
            for pair in old.toml:node.toml old.tar:assets.tar; do
                source="$renewal/${pair%:*}"
                dest="${pair#*:}"
                if test -f "$source" && ! test "$source" -ef "$dest"; then
                    cp "$source" "$renewal/revert"
                    mv -Tf "$renewal/revert" "$dest"
                fi
            done
            if test -f "$renewal/changed"; then
                rm -f -- "$state/node.toml"
                if test -f "$renewal/old.service"; then
                    if ! test -f "$renewal/old.tar"; then rm -f -- assets.tar "$state/assets.tar"; fi
                    cat "$renewal/old.service" >"$unit"
                    systemctl daemon-reload
                fi
            fi
            systemctl start marmot-fleet.service
            healthy 20
            rm -- "$renewal/switch"
        fi
        rm -f -- "$renewal/assets.tar" "$renewal/node.toml"
        exit 0 ;;
    esac
    if [ "$op" = restore ]; then
        if [ ! -f "$marker" ]; then
            matches "$old" marmot
            rm -f -- "candidate-$run"
            if test marmot -ef "$backup"; then rm -- "$backup"; fi
            exit 0
        fi
        matches "$old" "$backup"
        matches "$old" marmot || matches "$target" marmot
        if systemctl is-active --quiet marmot-fleet.service; then reserve_idle; fi
        systemctl stop marmot-fleet.service
        if [ -d "$saved" ]; then
            if [ -d "$state" ]; then mv -T "$state" "$state.failed-$run"; fi
            mv -T "$saved" "$state"
        fi
        if ! test marmot -ef "$backup"; then
            test "restoring-$run" -ef "$backup" || ln "$backup" "restoring-$run"
            mv -Tf "restoring-$run" marmot
        fi
        systemctl start marmot-fleet.service
        healthy 20
        rm -f -- "candidate-$run"
        rm -- "$marker"
        exit 0
    fi
    matches "$old" marmot
    test -d "$state" && test ! -L "$state" || exit 1
    systemctl is-active --quiet marmot-fleet.service
    if [ "$op" = inspect ]; then test -S "$state/.fleet-maintenance" || exit 76; exit 0; fi
    (set -C; cat >"candidate-$run")
    matches "$target" "candidate-$run"
    chmod 755 "candidate-$run"
    "./candidate-$run" check -config "$state/node.toml" >/dev/null
    ln marmot "$backup"
    reserve_idle
    touch "$marker"
    systemctl stop marmot-fleet.service
    cp -a --reflink=auto "$state" "$saved.tmp"
    mv -T "$saved.tmp" "$saved"
    mv -Tf "candidate-$run" marmot
    systemctl start marmot-fleet.service
    healthy 20
    exit 0 ;;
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
configure|bundle)
    if test "$op" = bundle; then tar --no-same-owner -xf -; else cat >node.toml; fi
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
if [ "${MARMOT_GENERATION:-}" = supervise ]; then
    install -m 600 "$CREDENTIALS_DIRECTORY/node.toml" node.toml
    if test -f "$CREDENTIALS_DIRECTORY/assets.tar"; then install -m 600 "$CREDENTIALS_DIRECTORY/assets.tar" assets.tar; fi
elif [ ! -f node.toml ]; then
    install -m 600 "$CREDENTIALS_DIRECTORY/node.toml" node.toml
fi
if [ ! -f identity.key ]; then
    install -m 600 "$CREDENTIALS_DIRECTORY/identity.key" identity.key
fi
if [ ! -e .initialized ]; then
    # Keep one-time credential setup behind active data-plane work.
    nice -n 10 /opt/marmot-fleet/marmot admin create -config node.toml -username owner -must-change <"$CREDENTIALS_DIRECTORY/initial.password"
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
    append_profiles
    if ./marmot generation supported 2>/dev/null; then
        printf '%s' "$run" >current
        chmod 644 current
        printf '%s\n' '[Service]' 'Environment=MARMOT_GENERATION=supervise' >>service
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
    healthy 10 ;;
*) exit 2 ;;
esac

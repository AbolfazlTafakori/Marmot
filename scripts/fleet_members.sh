#!/bin/sh
# Run only in the disposable Debian QEMU guest with no external network.
set -eu
test "$(cat /proc/1/comm)" = systemd
test -f /qa/guest-only
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
MARMOT_MEMBER_CLIENTS=$(cat /qa/clients)
MARMOT_HELD_TCP=$(cat /qa/held)
export MARMOT_MEMBER_CLIENTS MARMOT_HELD_TCP
echo_server=/qa/flow.py
if test "$MARMOT_HELD_TCP" -gt 0; then
    ulimit -n 131072
    echo_server=/qa/fleet_capacity.py
fi
echo "QA BOOT $(uname -r) $(systemctl --version | head -1)"
trap 'echo QA-STOP' EXIT
for mod in tun ip_gre ip6_gre sit ipip fou; do modprobe "$mod" || echo "MODULE $mod unavailable"; done
ip link add lab type bridge
ip link set lab up
for spec in left:1 right:2 extra:3; do
    side=${spec%:*}
    n=${spec#*:}
    ip netns add "$side"
    ip -n "$side" link set lo up
    dev=v$n
    ip link add "$dev" type veth peer name "p$n"
    ip link set "p$n" master lab
    ip link set "p$n" up
    ip link set "$dev" netns "$side"
    ip -n "$side" link set "$dev" up
    ip -n "$side" addr add "192.0.2.$n/24" dev "$dev"
    ip -n "$side" addr add "2001:db8::$n/64" dev "$dev" nodad
    dir=/opt/marmot-$side
    mkdir "$dir"
    ln /qa/marmot "$dir/marmot"
    echo "$side" >"$dir/attempt"
    sed -e "s/marmot-fleet/marmot-$side/g" -e "s/@RUN@/$side/g" -e 's/@URL@/https:\/\/127.0.0.1:7444/g' -e 's/@OP@/configure/g' /qa/bootstrap.sh >"$dir/configure"
done
ip netns exec right python3 "$echo_server" server &
ip netns exec extra python3 "$echo_server" server &
check_pair(){
    for side in right left extra; do
        dir=/opt/marmot-$side
        fixture=/qa/fixtures/$mode/$side
        if test "$side" = extra; then tar -xf "$fixture/1.tar" -C "$fixture" || return 1; fi
        cp "$fixture/identity.key" "$dir/"
        rm -f "/var/lib/private/marmot-$side/assets.tar" "$dir/assets.tar" "/var/lib/private/marmot-$side/node.toml" "/var/lib/private/marmot-$side/identity.key"
        if test -f "$fixture/assets.tar"; then cp "$fixture/assets.tar" "$dir/"; fi
        sh "$dir/configure" <"$fixture/node.toml" || return 1
        printf %s ABCDEFGHIJKLMNOPQRSTUVWXYZ >"$dir/current"
        sed "/^\[Service\]$/a NetworkNamespacePath=/run/netns/$side\\nEnvironment=MARMOT_TRACE_OPENS=1" "$dir/service" >"/etc/systemd/system/marmot-$side.service"
    done
    systemctl daemon-reload || return 1
    systemctl start --no-block marmot-left marmot-right || return 1
    ip netns exec left python3 /qa/probe.py client || return 1
    systemctl is-active --quiet marmot-left && systemctl is-active --quiet marmot-right || return 1
    ip netns exec left python3 /qa/members.py "$mode" || return 1
    return 0
}
while IFS= read -r mode <&3; do
    echo "QA START $mode"
    if check_pair; then echo "QA PASS $mode"; else
        echo "QA FAIL $mode"
        journalctl -u marmot-left --no-pager -o cat -g 'fleet open' -n 20 || true
        journalctl -u marmot-left -u marmot-right -u marmot-extra -n 35 --no-pager -o cat
    fi
    systemctl stop marmot-left marmot-right marmot-extra || true
    systemctl reset-failed || true
done 3</qa/modes
echo QA-DONE

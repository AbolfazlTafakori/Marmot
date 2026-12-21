#!/bin/sh
# Inside an unprivileged builder container. No host disk or KVM is required.
set -eu
mkdir -p /guest
tar -cf - bin sbin lib lib64 etc usr var/lib var/log root boot | tar -xf - -C /guest
cd /guest
mkdir -p dev proc sys run tmp opt home var/tmp qa
chmod 1777 tmp var/tmp
: >etc/fstab
: >etc/machine-id
cp /scripts/fleet_vm.sh qa/run
ram=1800
cores=2
if test "${MEMBERS:-0}" = 1; then
    held=${MARMOT_HELD_TCP:-0}
    case "$held" in *[!0-9]*) exit 2 ;; esac
    test "$held" -le 20000 || exit 2
    echo "$held" >qa/held
    if test "$held" -gt 0; then
        ram=5120
        cores=4
        cp /scripts/fleet_capacity.py qa/fleet_capacity.py
    fi
    cp /scripts/fleet_members.sh qa/run
    cp /scripts/fleet_members.py qa/members.py
    clients=${MARMOT_MEMBER_CLIENTS:-16}
    case "$clients" in *[!0-9]*) exit 2 ;; esac
    echo "$clients" >qa/clients
fi
cp /scripts/fleet_vm_probe.py qa/probe.py
cp /scripts/generation_probe.py qa/flow.py
cp /scripts/fleet_vm_live.py qa/live.py
cp /scripts/fleet_pressure.py qa/fleet_pressure.py
cp /build/candidate qa/candidate
chmod 755 qa/candidate
cp /project/internal/provision/bootstrap.sh qa/
cp /build/marmot qa/
chmod 755 qa/marmot
cp -a /build/fixtures qa/
touch qa/guest-only
printf '%s\n' "$@" >qa/modes
cat >etc/systemd/system/qa.service <<'UNIT'
[Unit]
Description=Offline fleet verification
SuccessAction=poweroff-force
FailureAction=poweroff-force
After=basic.target
Requires=basic.target
[Service]
Type=oneshot
StandardOutput=tty
StandardError=tty
TTYPath=/dev/ttyS0
TimeoutStartSec=60min
ExecStart=/bin/sh /qa/run
UNIT
if test "$ram" -gt 1800; then
    sed -i 's/^TimeoutStartSec=60min$/TimeoutStartSec=180min/' etc/systemd/system/qa.service
fi
cd /
truncate -s 1800M /disk
mkfs.ext4 -q -F -d /guest /disk
exec qemu-system-x86_64 -machine q35,accel=tcg -cpu max -smp "$cores" -m "$ram" -display none -serial stdio -no-reboot -nic none -kernel /vmlinuz -initrd /initrd.img -drive file=/disk,if=virtio,format=raw -append 'root=/dev/vda rw noresume console=ttyS0 quiet systemd.unit=qa.service panic=1'

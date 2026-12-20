FROM debian:13
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    qemu-system-x86 linux-image-amd64 systemd-sysv initramfs-tools busybox e2fsprogs \
    iproute2 iputils-ping openssl openvpn python3 kmod ca-certificates && apt-get clean

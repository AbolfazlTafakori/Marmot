FROM jrei/systemd-ubuntu:24.04
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends openssh-server openssl util-linux procps \
    && rm -f /etc/ssh/ssh_host_* && apt-get clean

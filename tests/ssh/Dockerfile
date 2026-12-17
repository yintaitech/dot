# Disposable fixture only, not a deployment image or product dependency.
FROM postgres:17.12-bookworm@sha256:1eff563f6c868b9b433566e9f3cf6e5c79fbd3b95bf70ec7277d376cdbfc50d7
RUN apt-get update \
    && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends openssh-server openssh-client openssl procps python3 strace \
    && dpkg-query -W openssh-server openssh-client openssl procps python3 strace \
    && rm -rf /var/lib/apt/lists/*

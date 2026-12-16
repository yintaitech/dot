# Runtime only; the exact CLI binary is built and tested in the read-only CI build job.
FROM debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e
ARG DOT_VERSION
ARG DOT_REVISION
ARG DOT_CLI_SHA256
LABEL org.opencontainers.image.title="Dot Authority" \
      org.opencontainers.image.source="https://github.com/yintaitech/dot" \
      org.opencontainers.image.version="${DOT_VERSION}" \
      org.opencontainers.image.revision="${DOT_REVISION}" \
      io.dot.cli.sha256="${DOT_CLI_SHA256}" \
      org.opencontainers.image.licenses="Apache-2.0"
RUN apt-get update && apt-get install -y --no-install-recommends openssh-server ca-certificates jq \
    && rm -rf /var/lib/apt/lists/* /etc/ssh/ssh_host_* \
    && groupadd -g 10001 dot && useradd -u 10001 -g 10001 -M -d /nonexistent -s /bin/sh dot \
    && usermod -p '*' dot \
    && groupadd -g 10002 dot-admin && useradd -u 10002 -g 10002 -M -d /nonexistent -s /bin/sh dot-admin \
    && usermod -p '*' dot-admin \
    && install -d -m 0755 /opt/dot/bin /etc/dot /var/lib/dot /run/sshd \
    && install -d -o dot -g dot -m 0700 /var/lib/dot/spool
COPY --chmod=0755 dist/dot-linux-amd64 /opt/dot/bin/dot
COPY --chmod=0755 packaging/authority/entrypoint.sh /opt/dot/bin/authority-entrypoint
COPY packaging/authority/sshd_config /etc/ssh/dot_sshd_config
COPY LICENSE THIRD_PARTY_NOTICES.md /usr/share/doc/dot/
COPY third_party /usr/share/doc/dot/third_party
EXPOSE 2222
ENTRYPOINT ["/opt/dot/bin/authority-entrypoint"]

FROM debian:bookworm-20261104-slim@sha256:734a72b3d6142a71993b4bc580ca01d8ca687f77a2c422d96a961d3376b179bc AS agent-vm

ENV FACTORY_PROXY_URL=http://squid:3128 \
    FACTORY_DISPATCHER_HOST=dispatcher

RUN --mount=type=bind,from=image,target=/opt/factory-image \
    --mount=type=cache,target=/var/cache/factory-image \
    FACTORY_DOWNLOAD_CACHE=/var/cache/factory-image /opt/factory-image/agent-vm.sh system
RUN --mount=type=bind,source=bin,target=/opt/factory-bin \
    --mount=type=bind,from=image,target=/opt/factory-image \
    FACTORY_BIN_DIR=/opt/factory-bin /opt/factory-image/agent-vm.sh factory

# A container has no systemd and no PAM login, so the proxy settings of the recipe's
# /etc/factory/proxy.env are also the image's environment, for "docker exec". The
# entrypoint gives the file to the Nomad client, as systemd does on a VM. The smoke
# check compares the two.
ENV HTTPS_PROXY=http://squid:3128 \
    HTTP_PROXY=http://squid:3128 \
    https_proxy=http://squid:3128 \
    http_proxy=http://squid:3128 \
    NO_PROXY=localhost,127.0.0.1,169.254.169.254,metadata.google.internal,dispatcher \
    no_proxy=localhost,127.0.0.1,169.254.169.254,metadata.google.internal,dispatcher \
    DISABLE_AUTOUPDATER=1

CMD ["/bin/bash"]

FROM agent-vm AS local
RUN useradd --create-home --shell /bin/bash --groups factory-access engineer \
 && install -d -o agent -g agent -m 755 /work \
 && install -d -m 700 /var/lib/nomad
COPY client.hcl /etc/nomad.d/client.hcl
COPY entrypoint.sh /usr/local/bin/agent-machine
RUN chmod 755 /usr/local/bin/agent-machine
CMD ["/usr/local/bin/agent-machine"]

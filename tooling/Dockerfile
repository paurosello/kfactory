# Build one target with build.sh. Keep the Harness runtime's entrypoint and command.
ARG RUNTIME
FROM ${RUNTIME} AS runtime
ARG RUNTIME_USER
USER root
RUN test -n "$RUNTIME_USER" && apk add --no-cache git

FROM runtime AS go
RUN apk add --no-cache go make
USER ${RUNTIME_USER}
RUN git --version && go version && make --version

FROM runtime AS python
RUN apk add --no-cache python3 py3-pytest
USER ${RUNTIME_USER}
RUN git --version && python3 -m pytest --version

FROM runtime AS node
RUN apk add --no-cache nodejs npm
USER ${RUNTIME_USER}
RUN git --version && node --version && npm --version

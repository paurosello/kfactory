# The kfactory image: one static binary for the controller, the MCP server and the check of a
# repository's .kfactory/ files. The chart runs it as `controller` and `mcp-server`; a
# repository's CI runs it as `validate /repo`.
#
#   docker build --build-arg VERSION=<version> -t <registry>/kfactory:<version> .
#
# Without buildx the binary is built for the build machine's architecture; with buildx,
# --platform sets TARGETOS and TARGETARCH.

FROM golang:1.27@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN export CGO_ENABLED=0 GOOS="${TARGETOS:-linux}" GOARCH="${TARGETARCH:-$(go env GOARCH)}" \
    && bash internal/licenses.sh > /tmp/THIRD_PARTY_NOTICES.txt \
    && go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/kfactory .

# CA certificates included, runs as the non-root user 65532 (the chart sets its own user).
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/kfactory /kfactory
COPY --from=build /tmp/THIRD_PARTY_NOTICES.txt /THIRD_PARTY_NOTICES.txt
COPY --from=build /src/LICENSE /LICENSE
USER nonroot:nonroot
ENTRYPOINT ["/kfactory"]

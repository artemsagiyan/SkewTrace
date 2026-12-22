FROM golang:1.26-alpine AS build
WORKDIR /src

COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
COPY web ./web

RUN CGO_ENABLED=0 go build -buildvcs=false -trimpath -o /out/skewtrace ./cmd/server \
 && CGO_ENABLED=0 go build -buildvcs=false -trimpath -o /out/skewctl ./cmd/skewctl \
 && CGO_ENABLED=0 go build -buildvcs=false -trimpath -o /out/skewagent ./cmd/agent

FROM alpine:3.20
RUN addgroup -S skewtrace && adduser -S -G skewtrace skewtrace \
 && mkdir -p /var/lib/skewtrace /etc/skewtrace \
 && chown skewtrace:skewtrace /var/lib/skewtrace
COPY --from=build /out/skewtrace /usr/local/bin/skewtrace
COPY --from=build /out/skewctl /usr/local/bin/skewctl
COPY --from=build /out/skewagent /usr/local/bin/skewagent
USER skewtrace
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/skewtrace"]

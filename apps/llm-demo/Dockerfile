# The structured-output demo: one static Go binary with the page
# embedded, on distroless as uid 65532. Built by CI (build-llm-demo).
FROM golang:1.25-alpine@sha256:1ae0735f00daffa3aaf1363a5184c0d2dc55c78e3db4ec70241cdac97bf84b59 AS build
WORKDIR /src
COPY go.mod ./
COPY cmd/ cmd/
COPY internal/ internal/
RUN CGO_ENABLED=0 go test ./... && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/llm-demo ./cmd/llm-demo

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build /out/llm-demo /llm-demo
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/llm-demo"]

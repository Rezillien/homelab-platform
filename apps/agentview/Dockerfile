# AgentView: one static Go binary on distroless, as uid
# 65532. Built by CI (build-agentview, kaniko) from this directory; the
# tests run in CI's go job (they need envtest), not here.
FROM golang:1.26-alpine@sha256:d8fb4fff81351d1107e8cf6e1e542e556dcb78bb55e70631c65813e4a4e685dd AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY api/ api/
COPY cmd/ cmd/
COPY internal/ internal/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/agentview ./cmd

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build /out/agentview /agentview
USER 65532:65532
EXPOSE 8080 8081
ENTRYPOINT ["/agentview"]

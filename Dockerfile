# syntax=docker/dockerfile:1

FROM golang:1.26.3-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=0.3.0-dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
RUN mkdir -p /out && mkdir -m 1777 /out/tmp && \
    CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.buildDate=${BUILD_DATE}" \
    -o /out/pathshape ./cmd/pathshape

FROM scratch
COPY --from=build /out/tmp /tmp
COPY --from=build /out/pathshape /pathshape
COPY LICENSE NOTICE THIRD_PARTY_NOTICES /
ENTRYPOINT ["/pathshape"]

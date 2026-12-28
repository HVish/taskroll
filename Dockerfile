# The server (`taskroll server`) as a container: one static binary, no shell,
# not root. See "Hosting a tracker" in the README.
FROM --platform=$BUILDPLATFORM golang:1.26.12 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /taskroll ./cmd/taskroll

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /taskroll /taskroll
WORKDIR /data
ENTRYPOINT ["/taskroll"]

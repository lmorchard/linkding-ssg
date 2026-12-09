FROM golang:alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /linkding-ssg .

FROM alpine:3.21

RUN apk add --no-cache ca-certificates && mkdir -p /data /out
COPY --from=builder /linkding-ssg /usr/local/bin/linkding-ssg

WORKDIR /
ENV LINKDING_SNAPSHOT_PATH=/data/bookmarks.json \
    LINKDING_OUTPUT_DIR=/out

ENTRYPOINT ["/usr/local/bin/linkding-ssg"]
CMD ["sync"]

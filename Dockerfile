FROM golang:alpine AS builder

# Stamped into the binary so `linkding-ssg version` inside a container names the
# release the image was built from. docker.yml passes these from
# docker/metadata-action; a bare `docker build` keeps the defaults.
ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_DATE=unknown

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build \
    -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${BUILD_DATE}" \
    -o /linkding-ssg .

FROM alpine:3.21

RUN apk add --no-cache ca-certificates && mkdir -p /data /out
COPY --from=builder /linkding-ssg /usr/local/bin/linkding-ssg
COPY docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh

WORKDIR /
ENV LINKDING_SNAPSHOT_PATH=/data/bookmarks.json \
    LINKDING_OUTPUT_DIR=/out

# The entrypoint holds a lock in the data volume for the life of the process, so
# concurrent runs (a manual build and a scheduled tick) cannot render at once.
ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
CMD ["sync"]

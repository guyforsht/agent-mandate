# Stage 1: compile the program. This image has the Go tools and is thrown away.
FROM golang:1.27.5-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /authority ./cmd/authority && mkdir /data

# Stage 2: the image that runs. The signing key is not in it: Compose mounts it when it starts.
FROM scratch
COPY --from=build /authority /authority
# A new mandate gets the rules that the companies have now. Changing them needs a new build.
COPY policy.json /policy.json
# The user below must be able to write here. Compose mounts a volume on it.
COPY --from=build --chown=65534:65534 /data /data
USER 65534:65534
ENV LISTEN=:8081 LISTEN_BROKERS=:8082
ENTRYPOINT ["/authority"]

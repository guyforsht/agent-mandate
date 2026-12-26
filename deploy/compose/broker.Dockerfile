# Stage 1: compile the program. This image has the Go tools and is thrown away.
FROM golang:1.27.5-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /broker ./cmd/broker && mkdir /data

# Stage 2: the image that runs. The keys are not in it: Compose mounts them when it starts.
FROM scratch
COPY --from=build /broker /broker
# The rules for every mandate. They are part of the image, so changing them needs a new build.
COPY policy.json /policy.json
# The user below must be able to write here. Compose mounts a volume on it.
COPY --from=build --chown=65534:65534 /data /data
USER 65534:65534
ENV LISTEN=:8080
ENTRYPOINT ["/broker"]

# Stage 1: compile the program. This image has the Go tools and is thrown away.
FROM golang:1.27.5-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /broker ./cmd/broker

# Stage 2: the image that runs. The keys are not in it: Compose mounts them when it starts.
FROM scratch
COPY --from=build /broker /broker
USER 65534:65534
ENV LISTEN=:8080
ENTRYPOINT ["/broker"]

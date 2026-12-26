# Stage 1: compile the program that signs the agent's requests.
FROM golang:1.27.5-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /agentsign ./cmd/agentsign

# Stage 2: the image that runs. The mandate and the agent's key are not in it.
FROM python:3.14-alpine
COPY --from=build /agentsign /usr/local/bin/agentsign
WORKDIR /agent
COPY agents/*.py ./
USER 65534:65534

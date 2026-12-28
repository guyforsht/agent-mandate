# Stage 1: compile the program. This image has the Go tools and is thrown away.
FROM golang:1.27.5-alpine AS build
WORKDIR /src
# Which fake company to build: company is an insurance company, phone is a phone company, and bank is a bank.
ARG PROGRAM=company
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /company ./cmd/$PROGRAM

# Stage 2: the image that runs. It is empty except for the program: no shell, no tools.
FROM scratch
COPY --from=build /company /company
USER 65534:65534
ENV LISTEN=:8080
ENTRYPOINT ["/company", "/company.json"]

FROM golang:1.23.6 AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -o /out/main .

FROM alpine:3.20
WORKDIR /app
COPY --from=build /out/main /app/main

EXPOSE 8080
CMD ["/app/main"]

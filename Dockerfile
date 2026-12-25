FROM golang:1.27.5 AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -o /out/main .

FROM alpine:3.25
WORKDIR /app
COPY --from=build /out/main /app/main

EXPOSE 8080
USER nobody
CMD ["/app/main"]

FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . ./
RUN CGO_ENABLED=0 go build -o /out/jackpotd ./cmd/jackpotd

FROM alpine:3.20
WORKDIR /app
COPY --from=build /out/jackpotd /app/jackpotd
EXPOSE 443
CMD ["/app/jackpotd"]

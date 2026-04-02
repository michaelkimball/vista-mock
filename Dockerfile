FROM golang:1.22-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /vista-mock .

FROM alpine:3.19
RUN apk add --no-cache ca-certificates
COPY --from=builder /vista-mock /usr/local/bin/vista-mock
COPY config/ /config/
EXPOSE 9096 19205 8876
ENV VISTA_MOCK_CONFIG=/config/rpcs.yaml
CMD ["/usr/local/bin/vista-mock"]

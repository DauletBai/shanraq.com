FROM golang:1.27.5-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY examples/shop/go.mod.tmpl examples/shop/go.mod
COPY examples/shop/go.sum.tmpl examples/shop/go.sum
WORKDIR /src/examples/shop
RUN go mod download && go mod verify
COPY . /src/
COPY examples/shop/_app/*.go ./
COPY postgres/migrations/000000_sessions*.sql migrations/
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -o /shop .

FROM scratch
COPY --from=build /shop /shop
USER 65532:65532
ENV HTTP_ADDR=:8091
EXPOSE 8091
ENTRYPOINT ["/shop"]

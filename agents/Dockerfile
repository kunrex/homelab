FROM golang:1.26-alpine AS build
WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY src ./src
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/agents ./src

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/agents /agents
EXPOSE 8080
ENTRYPOINT ["/agents"]
CMD ["run"]

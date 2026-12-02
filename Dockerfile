FROM golang:1.26-alpine AS source
WORKDIR /src
COPY go.mod main.go ./

FROM source AS test
COPY main_test.go ./
CMD ["go", "test", "./..."]

FROM source AS build
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /tinyhttp .

FROM scratch
COPY --from=build /tinyhttp /tinyhttp
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/tinyhttp"]

FROM golang:1.25-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/sg-server ./cmd/sg-server
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /sg-server ./cmd/sg-server
FROM ghcr.io/sagernet/sing-box:v1.14.9 AS sb
FROM python:3.13-alpine
COPY --from=sb /usr/local/bin/sing-box /usr/local/bin/sing-box
WORKDIR /app
COPY --from=builder /sg-server /usr/local/bin/sg-server
COPY requirements.txt .
RUN apk add --no-cache libstdc++ ca-certificates && pip install --no-cache-dir -r requirements.txt && sing-box version
COPY contract.py hardware.py core.py panel.py console_ui.py agent.py test_app.py test_console.py ./
COPY templates templates
COPY static static
RUN python -m unittest
RUN ln -s /usr/local/bin/sg-server /usr/local/bin/sg-control
CMD ["sg-server"]


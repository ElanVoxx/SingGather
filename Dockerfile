FROM ghcr.io/sagernet/sing-box:v1.14.9 AS sb
FROM python:3.13-alpine
COPY --from=sb /usr/local/bin/sing-box /usr/local/bin/sing-box
WORKDIR /app
COPY requirements.txt .
RUN apk add --no-cache libstdc++ ca-certificates && pip install --no-cache-dir -r requirements.txt && sing-box version
COPY contract.py hardware.py core.py panel.py agent.py test_app.py ./
COPY templates templates
COPY static static
RUN python -m unittest
CMD ["python","panel.py"]


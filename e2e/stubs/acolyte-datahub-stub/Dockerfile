# alt-data-hub stand-in for the acolyte-orchestrator staging slice: one Connect
# procedure over mutual TLS, backed by the slice's seed corpus. Stdlib only.
FROM python:3.13-alpine

WORKDIR /app
COPY main.py /app/main.py

EXPOSE 9443 9110

HEALTHCHECK --interval=3s --timeout=3s --start-period=2s --retries=20 \
    CMD python -c "import urllib.request; urllib.request.urlopen('http://127.0.0.1:9110/health').read()" || exit 1

CMD ["python", "/app/main.py"]

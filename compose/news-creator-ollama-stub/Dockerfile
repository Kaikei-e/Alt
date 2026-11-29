# Minimal Ollama-compatible stub used by the news-creator and
# acolyte-orchestrator staging slices: `/api/tags`, `/api/generate`, `/api/chat`
# and a deterministic `/v1/rerank`.
FROM python:3.13-slim

RUN pip install --no-cache-dir 'fastapi==0.118.0' 'uvicorn[standard]==0.30.6'

WORKDIR /app
COPY app.py deterministic_answers.py /app/

EXPOSE 11435

HEALTHCHECK --interval=3s --timeout=3s --start-period=2s --retries=10 \
    CMD python -c "import urllib.request; urllib.request.urlopen('http://127.0.0.1:11435/api/tags').read()" || exit 1

CMD ["python", "-m", "uvicorn", "app:app", "--host", "0.0.0.0", "--port", "11435", "--log-level", "info"]

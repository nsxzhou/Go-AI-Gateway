FROM python:3.11-slim

WORKDIR /app
COPY bench/baseline-fastapi/pyproject.toml ./
RUN pip install --no-cache-dir .
COPY bench/baseline-fastapi/app.py ./app.py

EXPOSE 8081
CMD ["uvicorn", "app:app", "--host", "0.0.0.0", "--port", "8081", "--workers", "2", "--no-access-log"]

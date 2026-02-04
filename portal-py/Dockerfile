FROM python:3.12-slim

WORKDIR /app

COPY requirements.txt /app/requirements.txt
RUN pip install --no-cache-dir -r /app/requirements.txt

COPY app /app/app
COPY static /app/static
COPY templates /app/templates

ENV TRM_TOKENS_FILE=/config/tokens.yml
ENV TRM_RANGE_DAYS=7
ENV TRM_BUCKET_SECONDS=60

EXPOSE 8080

CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "8080"]

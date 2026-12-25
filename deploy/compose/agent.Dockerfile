FROM python:3.14-alpine
WORKDIR /agent
COPY agents/*.py ./
USER 65534:65534
CMD ["python", "scripted_agent.py"]

FROM node:22-bookworm-slim
WORKDIR /app
ENV NODE_ENV=production
COPY package.json package-lock.json ./
RUN npm ci --omit=dev && npm cache clean --force
COPY src ./src
# Runs as root: Railway mounts volumes root-owned. Mount a volume at /data
# (Railway rejects Dockerfile VOLUME; use a Railway volume or docker run -v).
RUN mkdir -p /data
ENV DATA_DIR=/data PORT=4000
EXPOSE 4000
CMD ["node", "src/server.ts"]

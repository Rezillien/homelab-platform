# The portfolio as an image: the static build behind
# nginx-unprivileged (uid 101, port 8080). Built in CI by kaniko (see
# .gitlab-ci.yml, build-portfolio), run on the edge VM by podman.
#
# --ignore-scripts: no npm install hooks run. The build itself still runs
# vite and its plugins, which is why it happens here, in an unprivileged CI
# job, and never on the infra runner that holds the edge credentials.
FROM node:22.22-alpine AS build
WORKDIR /app
COPY package.json package-lock.json .npmrc ./
RUN npm ci --ignore-scripts --no-audit --no-fund
COPY . .
RUN npm run build

FROM nginxinc/nginx-unprivileged:1.30.5-alpine
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /app/build /usr/share/nginx/html
EXPOSE 8080

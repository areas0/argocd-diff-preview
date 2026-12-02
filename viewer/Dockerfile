# Static viewer for diff.json, built from the repo root: docker build -f viewer/Dockerfile viewer
FROM nginx:1.29-alpine
COPY web /usr/share/nginx/html
# Only these two variables may be substituted into the template; nginx's own $uri, $args, ... stay untouched.
ENV NGINX_ENVSUBST_FILTER="^(NGINX_LOCAL_RESOLVERS|ARGODIFF_READ_SAS)$" \
    NGINX_ENTRYPOINT_LOCAL_RESOLVERS=1
COPY nginx/default.conf.template /etc/nginx/templates/default.conf.template
COPY nginx/entrypoint.sh /docker-entrypoint.d/15-argo-diff-viewer.envsh
RUN chmod +x /docker-entrypoint.d/15-argo-diff-viewer.envsh
EXPOSE 8080

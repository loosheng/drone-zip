FROM scratch

COPY drone-zip-release /bin/drone-zip-release
ENTRYPOINT ["/bin/drone-zip-release"]

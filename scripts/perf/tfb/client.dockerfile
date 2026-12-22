FROM ubuntu:24.04
RUN apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -yqq --no-install-recommends wrk curl && rm -rf /var/lib/apt/lists/*
COPY query.sh /query.sh

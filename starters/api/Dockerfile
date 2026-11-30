# What `flop bog deploy` builds and runs. The first stage builds the bog. The
# last is its image: only what is copied into it is there when the bog runs.
#   bog-build  Rust, a C and C++ compiler, make, pkg-config, OpenSSL's headers
#   bog-run    Debian 13 with certificates, time zones and OpenSSL's libraries
# What else the build needs is an apt-get line in the first stage; what the
# running bog needs, one in the last.
FROM public.ecr.aws/g6n2v3s3/bog-build:1 AS build
WORKDIR /src
COPY . .
RUN cargo build --release

FROM public.ecr.aws/g6n2v3s3/bog-run:1
COPY --from=build /src/target/release/bog-starter /app/server
CMD ["/app/server"]

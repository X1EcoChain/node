## Docker Image

This repo includes a Dockerfile you can use to try out an X1 EcoChain node.

You can build the docker image with the following command:
```bash
make docker
```

If your build machine has an ARM-based chip, like Apple silicon (M1), the image is built for `linux/arm64` by default. To build for `x86_64`, add the `--platform` arg:

```bash
docker build --platform linux/amd64 -t x1ecochain/node -f Dockerfile .
```

Before you start the container, get a copy of `config.toml` & `genesis.json` from the release: https://github.com/X1EcoChain/node/releases, and make any changes you need. `config.toml` & `genesis.json` must be mounted into `/x1eco/config` inside the container. If `config.toml` & `genesis.json` are in `./config` in your current working directory, you can start the container with this command:
```bash
docker run -v $(pwd)/config:/x1eco/config --rm --name x1eco -it x1ecochain/node
```

You can also pass `geth` options to override settings in the configuration file:
```bash
docker run -v $(pwd)/config:/x1eco/config --rm --name x1eco -it x1ecochain/node --http.addr 0.0.0.0 --http.port 8545 --http.vhosts '*' --verbosity 3
```

If you need to open another shell, run:
```bash
docker exec -it x1eco /bin/bash
```

There is also a `docker-compose` file for local testing.

To use the container in Kubernetes, mount `config.toml` & `genesis.json` into the container with a configmap or secret:
```bash
containers:
  - name: x1eco
    image: ghcr.io/x1ecochain/node

    ports:
      - name: p2p
        containerPort: 30311
      - name: rpc
        containerPort: 8545
      - name: ws
        containerPort: 8546

    volumeMounts:
      - name: x1eco-config
        mountPath: /x1eco/config

  volumes:
    - name: x1eco-config
      configMap:
        name: cm-x1eco-config
```

Your configmap `cm-x1eco-config` should look like this:
```
apiVersion: v1
kind: ConfigMap
metadata:
  name: cm-x1eco-config
data:
  config.toml: |
    ...

  genesis.json: |
    ...

```

#!/bin/bash
set -e

X1ECO_CONFIG=${X1ECO_HOME}/config/config.toml
X1ECO_GENESIS=${X1ECO_HOME}/config/genesis.json

# Init genesis state if geth not exist
DATA_DIR=$(cat ${X1ECO_CONFIG} | grep -A1 '\[Node\]' | grep -oP '\"\K.*?(?=\")')

GETH_DIR=${DATA_DIR}/geth
if [ ! -d "$GETH_DIR" ]; then
  geth --datadir ${DATA_DIR} init ${X1ECO_GENESIS}
fi

exec "geth" "--config" ${X1ECO_CONFIG} "$@"

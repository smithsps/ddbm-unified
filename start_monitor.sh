#!/bin/bash

until ./ddbm-bot; do
    echo "discord-bot crashed, exit code $?. Restarting in 5..."
    sleep 5
done
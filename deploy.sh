#!/bin/bash

REMOTE_HOST="10.0.0.6"
REMOTE_USER="ddbmdiscordbot"
SSH_PASSWORD="REDACTED"

sshpass -p "$SSH_PASSWORD" scp "./ddbm-bot" "$REMOTE_USER@$REMOTE_HOST:~/ddbm-bot_new"
sshpass -p "$SSH_PASSWORD" scp "./.env" "$REMOTE_USER@$REMOTE_HOST:~/.env"

sshpass -p "$SSH_PASSWORD" ssh "$REMOTE_USER@$REMOTE_HOST" << 'EOF'
    # Stop the existing process
    if [ -f ".pid" ]; then
        echo "Stopping process with PID $(cat .pid)..."
        kill $(cat .pid)
    fi
    
    echo "Moving old binary to backup"
    mv "./ddbm-bot" "./ddbm-bot_bak"
    
    echo "Move in new binary"
    mv "./ddbm-bot_new" "./ddbm-bot"
    
    echo "Restarting Bot"
    nohup ./ddbm-bot > logs/console.txt 2>&1 &
EOF

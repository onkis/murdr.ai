#!/bin/sh
set -e

# Under gVisor, Docker's built-in resolver (127.0.0.11) does not work on a
# user-defined network, and Docker rewrites /etc/resolv.conf on every start. The
# server passes SANDBOX_DNS, so point the sandbox at a real resolver each time.
if [ -n "$SANDBOX_DNS" ]; then
    : > /etc/resolv.conf
    for ns in $(echo "$SANDBOX_DNS" | tr ',' ' '); do
        echo "nameserver $ns" >> /etc/resolv.conf
    done
fi

/usr/local/bin/sandbox-api &
SANDBOX_PID=$!
while ! nc -z 127.0.0.1 8080; do sleep 0.1; done
echo "sandbox-api ready on :8080"
wait $SANDBOX_PID

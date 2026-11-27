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

# sandboxd is the container's main process: when it ends, the container ends
# and Docker restarts it. Docker's init (the sandbox is created with one)
# reaps the processes that commands leave behind.
exec /usr/local/bin/sandboxd

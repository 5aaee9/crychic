# crychic-vm: start a scenario's dev driver in the background and reach its
# VMs. Each checkout gets its own instance unless --instance names one.
{
  lib,
  stdenv,
  writeShellApplication,
  coreutils,
  util-linux,
  git,
  go,
  jq,
  openssh,
  systemd,
}:

writeShellApplication {
  name = "crychic-vm";
  meta.description = "Run Crychic scenarios in NixOS VMs";
  meta.platforms = lib.platforms.linux;
  runtimeInputs = [
    coreutils
    util-linux
    git
    go
    jq
    openssh
  ];
  text = ''
    system=${stdenv.hostPlatform.system}
    root=''${XDG_RUNTIME_DIR:-/tmp/crychic-vm-$UID}/crychic-vm

    usage() {
      cat >&2 <<'EOF'
    usage: crychic-vm [--instance NAME] COMMAND
      up [SCENARIO] [--src DIR] [--data DIR]  start SCENARIO (default: default) from the flake in DIR
      mcp [NODE]                              nsgo MCP on stdio; starts the default scenario if none runs
      ssh NODE [COMMAND...]                   a root shell or COMMAND on NODE
      vnc NODE [PORT]                         forward NODE's VNC to 127.0.0.1:PORT until interrupted
      use [DIR]                               point nsgo MCP at DIR, a worktree inside the checkout
                                              (default: the checkout), and stop the running server
      status                                  the instances and their nodes
      down                                    stop the instance
    The instance defaults to one per checkout: DIR, else the checkout of the current directory.
    env: CRYCHIC_VM_DATA keeps the app's data under DIR/NODE across runs
    EOF
      exit 2
    }

    checkout() {
      git -C "$1" rev-parse --show-toplevel 2>/dev/null || realpath -- "$1"
    }

    instance_for() {
      local dir=$1
      printf '%s-%s' "$(basename "$dir")" "$(printf '%s' "$dir" | sha256sum | cut -c1-8)"
    }

    running() {
      [ -e "$state/pid" ] && kill -0 "$(cat "$state/pid")" 2>/dev/null
    }

    up() {
      local scenario=default data=''${CRYCHIC_VM_DATA:-}
      while [ "$#" -gt 0 ]; do
        case $1 in
          --src) src=$(checkout "$2"); shift 2 ;;
          --data) data=$2; shift 2 ;;
          -*) usage ;;
          *) scenario=$1; shift ;;
        esac
      done
      if [ -z "$instance" ]; then
        instance=$(instance_for "$src")
      fi
      state=$root/$instance
      mkdir -p "$root"
      # Concurrent ups of one instance wait for the first, then reuse its VMs.
      exec 8>"$root/$instance.lock"
      flock 8
      if running; then
        if [ "$(cat "$state/scenario")" != "$scenario" ]; then
          echo "crychic-vm: $instance runs $(cat "$state/scenario"); run crychic-vm down first" >&2
          exit 1
        fi
        until [ -e "$state/nodes.json" ]; do
          running || break
          sleep 1
        done
        show "$instance"
        return
      fi
      rm -rf "$state"
      mkdir -p "$state/tmp"
      if [ -z "$data" ]; then
        data=$state/data
      fi
      mkdir -p "$data"
      data=$(realpath -- "$data")

      echo "crychic-vm: building $scenario from $src" >&2
      local driver
      driver=$(nix build --no-link --print-out-paths "$src#vmTests.$system.$scenario.dev")
      echo "$scenario" > "$state/scenario"
      echo "$src" > "$state/src"

      # The driver keeps VM state, VLAN switches and vsock sockets under
      # XDG_RUNTIME_DIR and TMPDIR, so both are per instance.
      XDG_RUNTIME_DIR=$state/tmp TMPDIR=$state/tmp \
        CRYCHIC_VM_SRC=$src \
        CRYCHIC_VM_GOCACHE=$(go env GOCACHE) \
        CRYCHIC_VM_GOMODCACHE=$(go env GOMODCACHE) \
        CRYCHIC_VM_DATA=$data \
        CRYCHIC_VM_STATE=$state \
        setsid "$driver/bin/nixos-test-driver" 8>&- \
        </dev/null >"$state/driver.log" 2>&1 &
      echo $! > "$state/pid"

      echo "crychic-vm: booting $instance; log in $state/driver.log" >&2
      local deadline=$((SECONDS + 600))
      until [ -e "$state/nodes.json" ]; do
        if [ "$SECONDS" -ge "$deadline" ]; then
          down
          echo "crychic-vm: the VMs were not ready after 10 minutes" >&2
          exit 1
        fi
        if ! running; then
          tail -n 30 "$state/driver.log" >&2
          echo "crychic-vm: the driver exited before the VMs were ready" >&2
          exit 1
        fi
        sleep 1
      done
      show "$instance"
    }

    show() {
      local dir=$root/$1
      [ -e "$dir/nodes.json" ] || return 0
      echo "$1: $(cat "$dir/scenario") from $(cat "$dir/src")" >&2
      jq -r 'keys_unsorted[] | "  \(.)"' "$dir/nodes.json" >&2
    }

    status() {
      local found=
      for dir in "$root"/*/; do
        if ! { [ -e "$dir/pid" ] && kill -0 "$(cat "$dir/pid")" 2>/dev/null; }; then
          continue
        fi
        found=1
        show "$(basename "$dir")"
      done
      [ -n "$found" ] || echo "crychic-vm: no instance runs" >&2
    }

    down() {
      if running && [ -e "$state/nodes.json" ]; then
        # Power the guests off first, so the app gets SIGTERM and exits cleanly
        # instead of reporting a crash on its next start.
        for node in $(jq -r 'keys_unsorted[]' "$state/nodes.json"); do
          (node_ssh "$node" -o ConnectTimeout=5 -- systemctl poweroff --no-block) 2>/dev/null || true
        done
        for _ in $(seq 30); do
          pgrep -f "qemu-system.*$state/" >/dev/null || break
          sleep 1
        done
      fi
      if running; then
        local pid
        pid=$(cat "$state/pid")
        kill -TERM -- "-$pid" 2>/dev/null || kill -TERM "$pid"
        for _ in $(seq 100); do
          kill -0 "$pid" 2>/dev/null || break
          sleep 0.1
        done
        kill -KILL -- "-$pid" 2>/dev/null || true
      fi
      rm -rf "$state"
    }

    require_running() {
      if ! running; then
        echo "crychic-vm: $instance does not run; see crychic-vm status" >&2
        exit 1
      fi
    }

    # node_ssh NODE [SSH-OPTION...] [-- COMMAND...]
    node_ssh() {
      local node=$1 sock opts=()
      shift
      while [ "$#" -gt 0 ] && [ "$1" != -- ]; do
        opts+=("$1")
        shift
      done
      [ "$#" -gt 0 ] && shift
      sock=$(jq -er --arg n "$node" '.[$n]' "$state/nodes.json") || {
        echo "crychic-vm: no node $node in $instance" >&2
        exit 1
      }
      exec ssh -o ProxyCommand="${systemd}/lib/systemd/systemd-ssh-proxy vsock-mux/$sock 22" \
        -o ProxyUseFdpass=yes -o User=root -o StrictHostKeyChecking=no \
        -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR "''${opts[@]}" "$node" "$@"
    }

    free_port() {
      local port
      for port in $(seq 5901 5999); do
        if ! (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null; then
          echo "$port"
          return
        fi
      done
      echo "crychic-vm: no free port in 5901-5999" >&2
      exit 1
    }

    instance=''${CRYCHIC_VM_INSTANCE:-}
    if [ "''${1:-}" = --instance ]; then
      [ "$#" -ge 2 ] || usage
      instance=$2
      shift 2
    fi
    [ "$#" -gt 0 ] || usage
    cmd=$1
    shift
    src=$(checkout "$PWD")
    if [ -z "$instance" ] && [ "$cmd" != up ]; then
      instance=$(instance_for "$src")
    fi
    state=$root/$instance

    case $cmd in
      up) up "$@" ;;
      status) status ;;
      down) down ;;
      ssh)
        [ "$#" -gt 0 ] || usage
        require_running
        node=$1
        shift
        if [ "$#" -gt 0 ]; then
          node_ssh "$node" -- "$@"
        else
          node_ssh "$node"
        fi
        ;;
      vnc)
        [ "$#" -gt 0 ] || usage
        require_running
        port=''${2:-$(free_port)}
        echo "crychic-vm: VNC of $1 on 127.0.0.1:$port, no password; Control+C stops" >&2
        node_ssh "$1" -N -L "127.0.0.1:$port:127.0.0.1:5900"
        ;;
      use)
        require_running
        target=$(realpath -- "''${1:-$src}")
        case $target/ in
          "$(cat "$state/src")"/*) ;;
          *)
            echo "crychic-vm: $target is outside $(cat "$state/src"), which the VMs share" >&2
            exit 1
            ;;
        esac
        for node in $(jq -r 'keys_unsorted[]' "$state/nodes.json"); do
          # Only clients run nsgo; the client reconnects on its next call.
          (node_ssh "$node" -- "command -v crychic-mcp >/dev/null || exit 0
            echo $(printf %q "$target") > /run/crychic-vm.target
            pkill -f '[g]o tool nsgo mcp' || true")
        done
        echo "crychic-vm: nsgo MCP now runs $target" >&2
        ;;
      mcp)
        # A VM another caller is still booting has no nodes.json yet; up waits for it.
        if ! running || [ ! -e "$state/nodes.json" ]; then
          up "$(cat "$state/scenario" 2>/dev/null || echo default)" >&2
        fi
        node=''${1:-$(jq -r 'keys_unsorted[0]' "$state/nodes.json")}
        node_ssh "$node" -- crychic-mcp
        ;;
      *) usage ;;
    esac
  '';
}

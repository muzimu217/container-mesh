#!/usr/bin/env bash
# ============================================================
# container-mesh — 本地测试套件
# ============================================================
# 全程不需要外网：relay 在本机随机端口启动，peer 用真实
# WebSocket + SPAKE2 + AES-GCM 走完整个链路。
#
# 用法:
#   bash tests/run-tests.sh            # 全部
#   bash tests/run-tests.sh --verbose  # 显示每个用例
#   bash tests/run-tests.sh --quick    # 跳过 Go 单测, 只跑端到端
#   bash tests/run-tests.sh --large    # 追加大文件传输测试 (默认 1GiB,
#                                      # 用 LARGE_MB=2048 调整)
#
# 退出码: 0 全部通过 | 1 有失败
# ============================================================
set -u

# ★ THE HARNESS TALKS ONLY TO 127.0.0.1, SO IT MUST NOT USE A PROXY. ★
#
# On 2026-12-04 the whole e2e route failed at its first health check:
# the operator's local proxy (127.0.0.1:7897) had come up since the
# previous green run, and every curl in this script was sent THROUGH
# it — the proxy answered 502 for 127.0.0.1:<port> because it does not
# connect back to the loopback port a local relay is listening on.
# The relay itself was up the whole time ("relay listening on ...").
#
# ⇒ The harness unsets every proxy variable and pins NO_PROXY, so the
# ⇒ route passes whether or not the operator is running a proxy.
unset http_proxy https_proxy all_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY
export NO_PROXY=127.0.0.1,localhost
export no_proxy=127.0.0.1,localhost

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
VERBOSE="no"
QUICK="no"
LARGE="no"
for arg in "$@"; do
    case "$arg" in
        --verbose) VERBOSE="yes" ;;
        --quick)   QUICK="yes" ;;
        --large)   LARGE="yes" ;;
    esac
done

PASS=0
FAIL=0
FAILED_NAMES=""

ok() {
    PASS=$((PASS + 1))
    [ "$VERBOSE" = "yes" ] && printf '  \033[32m✓\033[0m %s\n' "$1"
    return 0
}

bad() {
    FAIL=$((FAIL + 1))
    FAILED_NAMES="$FAILED_NAMES
  - $1: $2"
    printf '  \033[31m✗\033[0m %s — %s\n' "$1" "$2"
}

assert_eq() {
    local name="$1" expect="$2" actual="$3"
    if [ "$expect" = "$actual" ]; then ok "$name"; else bad "$name" "期望 [$expect], 实际 [$actual]"; fi
}

assert_ok() {
    local name="$1"; shift
    if "$@" >/dev/null 2>&1; then ok "$name"; else bad "$name" "命令失败: $*"; fi
}

assert_file_eq() {
    local name="$1" a="$2" b="$3"
    if [ ! -f "$a" ]; then bad "$name" "缺少文件 $a"; return; fi
    if [ ! -f "$b" ]; then bad "$name" "缺少文件 $b"; return; fi
    if cmp -s "$a" "$b"; then ok "$name"; else bad "$name" "内容不一致: $a vs $b"; fi
}

section() { printf '\n\033[1m%s\033[0m\n' "$1"; }

# wait_log FILE PATTERN SECONDS — 轮询日志直到出现模式或超时
wait_log() {
    local file="$1" pattern="$2" seconds="$3"
    local iterations=$((seconds * 4))
    local i
    for i in $(seq 1 "$iterations"); do
        if grep -q "$pattern" "$file" 2>/dev/null; then return 0; fi
        sleep 0.25
    done
    return 1
}

TMP="$(mktemp -d)"
RELAY_PID=""
# Every anchor the exec section starts, so an interrupted run leaves none.
EXEC_PIDS=""
cleanup() {
    if [ -n "$RELAY_PID" ]; then
        kill "$RELAY_PID" 2>/dev/null
        wait "$RELAY_PID" 2>/dev/null
    fi
    for exec_pid in $EXEC_PIDS; do
        kill "$exec_pid" 2>/dev/null
    done
    # A FAILED RUN KEEPS ITS EVIDENCE.
    #
    # The temp directory used to be removed unconditionally, which meant
    # a red run took its own logs with it. The next round then had
    # nothing but the assertion names to work from — and a red that
    # cannot be diagnosed cannot be fixed, only re-run. That is exactly
    # what happened: an intermittent red in the credential-enrolment
    # section (join exit code 1) was re-run nine times and never
    # reproduced, because the evidence that would have named the cause
    # was deleted on the way out.
    #
    # So: on failure the directory is KEPT, and its path is printed, so
    # the logs survive until somebody reads them. On success it is
    # removed, because a green run's logs are worth nothing.
    if [ "$FAIL" -ne 0 ]; then
        printf '\n\033[31m失败：证据保留在 %s\033[0m\n' "$TMP"
        return 0
    fi
    rm -rf "$TMP"
}
trap cleanup EXIT INT TERM

BIN="$TMP/cmesh"

# ---------------------------------------------------------------
section "0. 构建"
# The cmeshtest tag compiles the outbound-address policy out of the binary.
# The end-to-end suite needs that: it runs the whole product against a
# listener on 127.0.0.1 through the logical name
# cmesh-test.127.0.0.1.nip.io, which the policy refuses by design. The
# release build and the CI build never set this tag, so the shipped binary
# has no such escape.
if ( cd "$ROOT" && go build -tags cmeshtest -o "$BIN" ./cmd/cm ); then
    ok "go build"
else
    bad "go build" "编译失败"
    printf '\n无法继续, 构建失败\n'
    exit 1
fi

# ---------------------------------------------------------------
if [ "$QUICK" = "no" ]; then
    section "1. Go 单元测试"
    # The unit test output is CAPTURED, and printed only when it fails.
    #
    # The script used to run `go test ./...` straight to the console and
    # then, on failure, report only the words "单元测试失败". A red in
    # there is a red in ANY package, and the package was the first thing
    # the operator needs to know — so the output was thrown away at
    # exactly the moment it became useful.
    #
    # The rule is the same one the credential section follows: a red
    # prints its evidence.
    #
    # -p 4 把同时编译/运行的包数压到 CI runner 的水平（2-4 核）。核多的
    # 机器上全并行会把 internal/mesh 里那些「预算只有 15-20 秒」的拨号挤
    # 到超时（quicTransportHandshakeTimeout=15s、quicHandshakeTimeout=20s），
    # 红的是本地压力而不是代码。同一个测试面，同一种压力口径。
    if ( cd "$ROOT" && go test ./... -p 4 ) > "$TMP/unit.log" 2>&1; then
        ok "go test ./..."
    else
        bad "go test ./..." "单元测试失败"
        printf '\n\033[31m--- go test ./... 的输出---\033[0m\n'
        grep -E "^(--- FAIL|FAIL|ok  |\s+.*_test\.go:)" "$TMP/unit.log" | head -60
        printf '\n'
    fi

    section "2. 静态检查"
    if ( cd "$ROOT" && go vet ./... ); then ok "go vet"; else bad "go vet" "vet 报告问题"; fi
    UNFMT="$( cd "$ROOT" && gofmt -l . )"
    if [ -z "$UNFMT" ]; then ok "gofmt"; else bad "gofmt" "未格式化: $UNFMT"; fi
fi

# ---------------------------------------------------------------
section "3. probe 退出码契约"
"$BIN" probe --skip-network --device "$TMP/no-such-tun" --json > "$TMP/probe.json" 2>/dev/null
code=$?
assert_eq "无 TUN 且跳过网络 → exit 20" "20" "$code"
if python3 -c "import json,sys; json.load(open('$TMP/probe.json'))" 2>/dev/null; then
    ok "probe 输出是合法 JSON"
else
    bad "probe 输出是合法 JSON" "无法解析"
fi

# ---------------------------------------------------------------
section "4. 端到端: 消息 + 文件"
PORT=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1]);s.close()')
"$BIN" relay --addr "127.0.0.1:$PORT" > "$TMP/relay.log" 2>&1 &
RELAY_PID=$!

# ★ THE HEALTH-CHECK BUDGET IS 20 s, NOT 5 s. ★ It was 50 x 0.1 s,
# and on 2026-12-04, with the machine's load at 15 (the operator's own
# apps, nothing of this suite's), the relay came up AFTER the budget:
# its own log said "relay listening on ..." while the check had already
# given up. A health-check budget is a wall-clock number, not a
# correctness property; the property is "the relay answers /healthz
# when it is up" — and a relay that never answers still fails the
# case, only twenty seconds later. The product's own dial budgets are
# 15-20 s; the harness now waits as long as the product does.
ready="no"
for _ in $(seq 1 200); do
    if curl -sf "http://127.0.0.1:$PORT/healthz" >/dev/null 2>&1; then ready="yes"; break; fi
    sleep 0.1
done
if [ "$ready" = "yes" ]; then ok "relay 启动"; else
    bad "relay 启动" "健康检查未通过"
    cat "$TMP/relay.log"
    exit 1
fi

WS="ws://127.0.0.1:$PORT/ws"
CODE="test-code-$$"

mkdir -p "$TMP/src" "$TMP/dst"
# 1 MiB + 37 字节: 跨越多个 chunk 且不是 chunk 的整数倍
head -c 1048613 /dev/urandom > "$TMP/src/payload.bin"
SRC_SUM=$(shasum -a 256 "$TMP/src/payload.bin" | awk '{print $1}')

"$BIN" recv --relay "$WS" --code "$CODE" --name beta --out "$TMP/dst" --stay=false \
    > "$TMP/recv.log" 2>&1 &
RECV_PID=$!
sleep 0.4
"$BIN" send --relay "$WS" --code "$CODE" --name alpha \
    --file "$TMP/src/payload.bin" --message "hello-e2e" --stay=false \
    > "$TMP/send.log" 2>&1
SEND_RC=$?
wait "$RECV_PID" 2>/dev/null
RECV_RC=$?

assert_eq "send 退出码" "0" "$SEND_RC"
assert_eq "recv 退出码" "0" "$RECV_RC"
assert_file_eq "接收文件与源文件一致" "$TMP/src/payload.bin" "$TMP/dst/payload.bin"

DST_SUM=""
[ -f "$TMP/dst/payload.bin" ] && DST_SUM=$(shasum -a 256 "$TMP/dst/payload.bin" | awk '{print $1}')
assert_eq "SHA-256 一致" "$SRC_SUM" "$DST_SUM"

if [ -f "$TMP/dst/payload.bin.part" ]; then
    bad "无残留 .part 文件" "发现 payload.bin.part"
else
    ok "无残留 .part 文件"
fi

# ---------------------------------------------------------------
section "4b. 端到端: 零字节文件"
# 回归: 空文件曾因 have==offer.Size 被误判为"已完整"而无法传输
CODE0="zero-byte-$$"
mkdir -p "$TMP/dst0"
: > "$TMP/src/empty.bin"
"$BIN" recv --relay "$WS" --code "$CODE0" --name beta --out "$TMP/dst0" --stay=false \
    > "$TMP/recv0.log" 2>&1 &
RECV0_PID=$!
sleep 0.4
"$BIN" send --relay "$WS" --code "$CODE0" --name alpha \
    --file "$TMP/src/empty.bin" --stay=false > "$TMP/send0.log" 2>&1
SEND0_RC=$?
wait "$RECV0_PID" 2>/dev/null
RECV0_RC=$?
assert_eq "零字节 send 退出码" "0" "$SEND0_RC"
assert_eq "零字节 recv 退出码" "0" "$RECV0_RC"
if [ -f "$TMP/dst0/empty.bin" ] && [ ! -s "$TMP/dst0/empty.bin" ]; then
    ok "零字节文件已落盘且大小为 0"
else
    bad "零字节文件已落盘且大小为 0" "文件缺失或非空"
fi
if grep -q "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" "$TMP/send0.log"; then
    ok "零字节 SHA-256 正确"
else
    bad "零字节 SHA-256 正确" "未看到空串哈希"
fi
if [ -f "$TMP/dst0/empty.bin.part" ]; then
    bad "零字节无残留 .part" "发现 empty.bin.part"
else
    ok "零字节无残留 .part"
fi

# ---------------------------------------------------------------
section "4c. 端到端: 覆盖保护与显式放开"
CODE_F="force-$$"
mkdir -p "$TMP/dstF"
head -c 4096 /dev/urandom > "$TMP/src/dup.bin"
printf 'OLD CONTENT' > "$TMP/dstF/dup.bin"

# 默认必须拒绝覆盖
"$BIN" recv --relay "$WS" --code "$CODE_F" --name beta --out "$TMP/dstF" --stay=false \
    --pair-window 5s > "$TMP/recvF.log" 2>&1 &
RECVF_PID=$!
sleep 0.4
"$BIN" send --relay "$WS" --code "$CODE_F" --name alpha \
    --file "$TMP/src/dup.bin" --stay=false --pair-window 5s > "$TMP/sendF.log" 2>&1
SENDF_RC=$?
wait "$RECVF_PID" 2>/dev/null
if [ "$SENDF_RC" -ne 0 ]; then ok "默认拒绝覆盖同名文件"; else bad "默认拒绝覆盖同名文件" "竟然成功了"; fi
if [ "$(cat "$TMP/dstF/dup.bin")" = "OLD CONTENT" ]; then
    ok "被保护文件内容未变"
else
    bad "被保护文件内容未变" "原文件被改写"
fi

# --force 必须允许覆盖
CODE_F2="force2-$$"
"$BIN" recv --relay "$WS" --code "$CODE_F2" --name beta --out "$TMP/dstF" --stay=false \
    --force --pair-window 5s > "$TMP/recvF2.log" 2>&1 &
RECVF2_PID=$!
sleep 0.4
"$BIN" send --relay "$WS" --code "$CODE_F2" --name alpha \
    --file "$TMP/src/dup.bin" --stay=false --pair-window 5s > "$TMP/sendF2.log" 2>&1
SENDF2_RC=$?
wait "$RECVF2_PID" 2>/dev/null
assert_eq "--force 覆盖退出码" "0" "$SENDF2_RC"
assert_file_eq "--force 后内容为新文件" "$TMP/src/dup.bin" "$TMP/dstF/dup.bin"

# ---------------------------------------------------------------
section "4d. 端到端: 自动生成 code"
CODE_GEN_LOG="$TMP/gencode.log"
"$BIN" recv --relay "$WS" --out "$TMP/dstF" --stay=false --pair-window 5s \
    > "$CODE_GEN_LOG" 2>&1 &
GEN_PID=$!
sleep 1.2
GEN_CODE=$(grep -oE '[a-z2-9]{5}-[a-z2-9]{5}-[a-z2-9]{5}-[a-z2-9]{5}-[a-z2-9]{5}-[a-z2-9]' "$CODE_GEN_LOG" | head -1)
if [ -n "$GEN_CODE" ]; then
    ok "未指定 --code 时自动生成 (${GEN_CODE:0:11}…)"
    "$BIN" send --relay "$WS" --code "$GEN_CODE" --name alpha \
        --file "$TMP/src/dup.bin" --stay=false --pair-window 5s > "$TMP/sendG.log" 2>&1
    assert_eq "用生成的 code 传输退出码" "0" "$?"
else
    bad "未指定 --code 时自动生成" "日志中未找到 code"
    kill "$GEN_PID" 2>/dev/null
fi
wait "$GEN_PID" 2>/dev/null

# ---------------------------------------------------------------
section "5. 端到端: 断点续传"
CODE2="resume-code-$$"
mkdir -p "$TMP/dst2"
# 预置 400000 字节前缀, 模拟上次中断
head -c 400000 "$TMP/src/payload.bin" > "$TMP/dst2/payload.bin.part"

"$BIN" recv --relay "$WS" --code "$CODE2" --name beta --out "$TMP/dst2" --stay=false \
    > "$TMP/recv2.log" 2>&1 &
RECV2_PID=$!
sleep 0.4
"$BIN" send --relay "$WS" --code "$CODE2" --name alpha \
    --file "$TMP/src/payload.bin" --stay=false > "$TMP/send2.log" 2>&1
SEND2_RC=$?
wait "$RECV2_PID" 2>/dev/null
RECV2_RC=$?

assert_eq "续传 send 退出码" "0" "$SEND2_RC"
assert_eq "续传 recv 退出码" "0" "$RECV2_RC"
assert_file_eq "续传后文件一致" "$TMP/src/payload.bin" "$TMP/dst2/payload.bin"

# The sender reports the resume through its status channel, not through a log
# level, so this line is present at the default verbosity.
if grep -q "resuming:.*from 400000" "$TMP/send2.log"; then
    ok "从 400000 字节处续传"
else
    bad "从 400000 字节处续传" "日志中没有续传记录"
fi

# ---------------------------------------------------------------
section "6. 端到端: 错误码"
# 两端 code 不一致必须失败, 不能静默传输出错数据
CODE3="right-code-$$"
mkdir -p "$TMP/dst3"
# A short pair window is passed explicitly: the point of this case is that the
# two sides never meet, and with production defaults that takes minutes
# (they sit in different rooms until the retry budget runs out).
"$BIN" recv --relay "$WS" --code "wrong-code-$$" --name beta --out "$TMP/dst3" \
    --stay=false --pair-window 2s > "$TMP/recv3.log" 2>&1 &
RECV3_PID=$!
sleep 0.4
"$BIN" send --relay "$WS" --code "$CODE3" --name alpha \
    --file "$TMP/src/payload.bin" --stay=false --pair-window 2s \
    > "$TMP/send3.log" 2>&1
SEND3_RC=$?
wait "$RECV3_PID" 2>/dev/null
RECV3_RC=$?

if [ "$RECV3_RC" -ne 0 ]; then
    ok "错误 code 被拒绝 (recv 退出码 $RECV3_RC)"
else
    bad "错误 code 被拒绝" "recv 竟然成功退出"
fi
if [ -f "$TMP/dst3/payload.bin" ]; then
    bad "错误 code 未落盘文件" "不应产生 payload.bin"
else
    ok "错误 code 未落盘文件"
fi

# ---------------------------------------------------------------
section "7. 单元测试覆盖的安全性质"
if [ "$QUICK" = "no" ]; then
    if ( cd "$ROOT" && go test ./internal/secure/ -run 'TestSessionRejectsReplay|TestSessionRejectsTampered' -v 2>&1 | grep -q '^--- PASS' ); then
        ok "重放/篡改被拒绝"
    else
        bad "重放/篡改被拒绝" "测试未通过"
    fi
    if ( cd "$ROOT" && go test ./internal/peer/ -run 'TestCorruptPartialIsRejectedAndRemoved' >/dev/null 2>&1 ); then
        ok "损坏的 .part 不会被当作成功"
    else
        bad "损坏的 .part 不会被当作成功" "测试未通过"
    fi
else
    ok "跳过 (--quick)"
fi

# ---------------------------------------------------------------
section "8. 端到端: 断线重连 (杀掉 relay 后自动恢复会话)"
# 场景: 两端 --stay 常驻, relay 进程被杀并重启, 两端必须自动
# 重连、重新握手, 并且后续消息继续可达。
CODE8="reconnect-code-$$"

# The receiver starts first and stays up: it is the process that has to
# survive the relay outage and still show the second message.
"$BIN" recv --relay "$WS" --code "$CODE8" --name beta8 --out "$TMP" --stay \
    < /dev/null > "$TMP/recv8.log" 2>&1 &
RECV8_PID=$!

# The sender reads its second message from stdin, so stdin has to stay open
# across the relay outage and then deliver one line. That used to be a named
# pipe, but mkfifo(2) is not available everywhere: a seccomp profile that
# blocks it makes mkfifo fail, the shell then creates a REGULAR file at that
# path, the redirect reads it to EOF at once, and the sender never gets the
# line. The symptom was a bare "重连后消息可达 (m2)" failure with no clue
# that the setup, not the product, was broken.
#
# A plain pipe does the same job and needs no syscall beyond pipe(2):
#   - the writer sleeps first, so the line arrives after the relay is killed
#   - the reader sees EOF only after the line, so nothing is lost
#   - the sender's stdin loop keeps the session alive on EOF (it waits for
#     the context), so the process stays up for the assertion below
#
# The writer is started before the relay is killed, so the delay is measured
# from the same point the named pipe's writer was.
{ sleep 8; echo "m2-after-reconnect"; } | \
    "$BIN" send --relay "$WS" --code "$CODE8" --name alpha8 --message "m1-before-kill" --stay \
    > "$TMP/send8.log" 2>&1 &
SEND8_PID=$!

if wait_log "$TMP/recv8.log" "m1-before-kill" 20; then
    ok "重连前消息可达 (m1)"
else
    bad "重连前消息可达 (m1)" "recv 日志中未见 m1"
fi

# 杀掉 relay, 立即在同一个端口重启一个新 relay
kill "$RELAY_PID" 2>/dev/null
wait "$RELAY_PID" 2>/dev/null
"$BIN" relay --addr "127.0.0.1:$PORT" > "$TMP/relay8.log" 2>&1 &
RELAY_PID=$!
ready="no"
for _ in $(seq 1 200); do
    if curl -sf "http://127.0.0.1:$PORT/healthz" >/dev/null 2>&1; then ready="yes"; break; fi
    sleep 0.1
done
if [ "$ready" = "yes" ]; then ok "relay 重启"; else bad "relay 重启" "健康检查未通过"; fi

if wait_log "$TMP/recv8.log" "m2-after-reconnect" 45; then
    ok "重连后消息可达 (m2)"
else
    bad "重连后消息可达 (m2)" "45s 内未在 recv 日志看到 m2"
    printf -- '--- recv8.log ---\n'; cat "$TMP/recv8.log"
    printf -- '--- send8.log ---\n'; cat "$TMP/send8.log"
fi

kill "$RECV8_PID" "$SEND8_PID" 2>/dev/null
wait "$RECV8_PID" "$SEND8_PID" 2>/dev/null

# ---------------------------------------------------------------
section "9. 端到端: 多 relay 故障切换"
# 第一个 relay 端口没有进程 (连接立即被拒), 客户端必须自动
# 换到列表中的第二个 relay 并完成传输。
DEADPORT=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1]);s.close()')
PORT2=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1]);s.close()')
"$BIN" relay --addr "127.0.0.1:$PORT2" > "$TMP/relay9.log" 2>&1 &
RELAY9_PID=$!
ready="no"
for _ in $(seq 1 200); do
    if curl -sf "http://127.0.0.1:$PORT2/healthz" >/dev/null 2>&1; then ready="yes"; break; fi
    sleep 0.1
done
if [ "$ready" = "yes" ]; then ok "备用 relay 启动"; else bad "备用 relay 启动" "健康检查未通过"; fi

RELAY_LIST="ws://127.0.0.1:$DEADPORT/ws,ws://127.0.0.1:$PORT2/ws"
CODE9="fallback-code-$$"
mkdir -p "$TMP/dst9"
"$BIN" recv --relay "$RELAY_LIST" --code "$CODE9" --name beta9 --out "$TMP/dst9" --stay=false \
    > "$TMP/recv9.log" 2>&1 &
RECV9_PID=$!
sleep 0.4
"$BIN" send --relay "$RELAY_LIST" --code "$CODE9" --name alpha9 \
    --file "$TMP/src/payload.bin" --stay=false > "$TMP/send9.log" 2>&1
SEND9_RC=$?
wait "$RECV9_PID" 2>/dev/null
RECV9_RC=$?
kill "$RELAY9_PID" 2>/dev/null
wait "$RELAY9_PID" 2>/dev/null

assert_eq "故障切换 send 退出码" "0" "$SEND9_RC"
assert_eq "故障切换 recv 退出码" "0" "$RECV9_RC"
assert_file_eq "故障切换后文件一致" "$TMP/src/payload.bin" "$TMP/dst9/payload.bin"

# ---------------------------------------------------------------
if [ "$LARGE" = "yes" ]; then
    section "10. 端到端: 大文件 (${LARGE_MB:-1024} MiB)"
    MB="${LARGE_MB:-1024}"
    CODE10="large-code-$$"
    mkdir -p "$TMP/dst10"
    echo "生成 ${MB} MiB 随机数据…"
    head -c $((MB * 1048576)) /dev/urandom > "$TMP/src/big.bin"
    BIG_SUM=$(shasum -a 256 "$TMP/src/big.bin" | awk '{print $1}')

    START=$(date +%s)
    "$BIN" recv --relay "$WS" --code "$CODE10" --name beta10 --out "$TMP/dst10" --stay=false \
        > "$TMP/recv10.log" 2>&1 &
    RECV10_PID=$!
    sleep 0.4
    "$BIN" send --relay "$WS" --code "$CODE10" --name alpha10 \
        --file "$TMP/src/big.bin" --stay=false > "$TMP/send10.log" 2>&1
    SEND10_RC=$?
    wait "$RECV10_PID" 2>/dev/null
    RECV10_RC=$?
    END=$(date +%s)

    assert_eq "大文件 send 退出码" "0" "$SEND10_RC"
    assert_eq "大文件 recv 退出码" "0" "$RECV10_RC"
    BIG_DST_SUM=""
    [ -f "$TMP/dst10/big.bin" ] && BIG_DST_SUM=$(shasum -a 256 "$TMP/dst10/big.bin" | awk '{print $1}')
    assert_eq "大文件 SHA-256 一致" "$BIG_SUM" "$BIG_DST_SUM"
    printf '  用时 %ss\n' "$((END - START))"
else
    section "10. 端到端: 大文件 (跳过, 用 --large 启用)"
    ok "跳过 (--large 未指定)"
fi

# ---------------------------------------------------------------
section "11. 端到端: 统一凭证一条命令入网 (M4-a)"
# The whole point of the team credential: a machine with NO identity and NO
# approval joins the network with ONE command. The acceptance runs the REAL
# cmesh CLI child processes (anchor → cred create → join), with no test-only
# transport fixture. Everything the account owner does happens once, before
# this: create the account, sign the anchor in, issue the credential.
#
# The discovery address must pass the PRODUCTION host policy
# (internal/discovery: loopback IPs and "localhost" are refused), so the
# credential carries a logical public hostname that resolves to this machine
# (nip.io wildcard DNS → 127.0.0.1). The child processes get NO_PROXY/no_proxy
# so the HTTP enroll/announce path connects directly to the local listener
# instead of through a local proxy. No host-policy relaxation, no bypass in
# production code.
CPHOST="cmesh-test.127.0.0.1.nip.io"
export NO_PROXY="$CPHOST,127.0.0.1,localhost"
export no_proxy="$NO_PROXY"
CPORT=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1]);s.close()')
CPASS="e2e-test-passphrase"
COWNER="$TMP/cred-owner"
CJOINER="$TMP/cred-joiner"
mkdir -p "$COWNER" "$CJOINER"

"$BIN" init --state "$COWNER" --passphrase "$CPASS" >/dev/null 2>&1
"$BIN" account create --state "$COWNER" --passphrase "$CPASS" >/dev/null 2>&1
"$BIN" account device-add --state "$COWNER" --device-passphrase "$CPASS" --account-passphrase "$CPASS" >/dev/null 2>&1
ACCT_PUB=$("$BIN" account show --state "$COWNER" --passphrase "$CPASS" 2>/dev/null | sed -n 's/^pubkey.hex //p')
if [ -n "$ACCT_PUB" ]; then
    "$BIN" serve-discovery --state "$COWNER" --addr "127.0.0.1:$CPORT" --account-pub "$ACCT_PUB" \
        --device-passphrase "$CPASS" > "$TMP/cred-anchor.log" 2>&1 &
    ANCHOR_PID=$!
    ready="no"
    for _ in $(seq 1 200); do
        if curl -sf "http://127.0.0.1:$CPORT/healthz" >/dev/null 2>&1; then ready="yes"; break; fi
        sleep 0.1
    done
    if [ "$ready" = "yes" ]; then
        ok "锚点启动"
        CRED=$("$BIN" cred create --state "$COWNER" --account-passphrase "$CPASS" \
            --disc "$CPHOST:$CPORT" --ttl 1h --max-devices 2 2>/dev/null | tail -1)
        case "$CRED" in
            cmesh1.*) ok "凭证签发（单行、以 cmesh1. 开头）" ;;
            *) bad "凭证签发（单行、以 cmesh1. 开头）" "得到 [${CRED:0:24}]" ;;
        esac
        # The joiner has NO identity file: the credential path must create it.
        # ONE command, no manual approval: self-minted certificate enrollment,
        # then announce + members stream.
        #
        # --timeout bounds the APPROVAL WAIT (how long the join waits for the
        # owner to approve it), not the member's lifetime: an approved member
        # is RESIDENT and runs until it is interrupted (systemd/docker stop
        # it). So the script asks for the resident shape explicitly with
        # --once (exit as soon as the device is a member); a device that is
        # never approved still gives up at the deadline with exit != 0.
        JOIN_LOG="$TMP/cred-join.log"
        "$BIN" join --state "$CJOINER" --device-passphrase "$CPASS" --cred "$CRED" --once --timeout 15s \
            > "$JOIN_LOG" 2>&1
        JOIN_RC=$?
        # A FAILED ENROLMENT PRINTS ITS OWN LOGS, RIGHT HERE.
        #
        # The credential section has failed intermittently (the join
        # exited 1, and the anchor's log never said "enrolled device").
        # Without this, the only trace was the assertion names — and the
        # join's own stderr, which names the refusal, went into a
        # directory that the cleanup removed. A red that cannot be read
        # cannot be diagnosed; it can only be re-run, which is how it
        # survived nine green re-runs and stayed unexplained.
        #
        # So the refusal is printed when it happens, while it is still
        # the only evidence there is.
        if [ "$JOIN_RC" != 0 ]; then
            printf '\n\033[31m--- join 的日志（退出码 %s）---\033[0m\n' "$JOIN_RC"
            cat "$JOIN_LOG"
            printf '\n\033[31m--- 锚点的日志（末尾 40 行）---\033[0m\n'
            tail -40 "$TMP/cred-anchor.log"
            printf '\n'
        fi
        assert_eq "join 子进程退出码" "0" "$JOIN_RC"
        if grep -q "Enrolled with a team credential" "$JOIN_LOG"; then
            ok "一条命令入网（无人工审批）"
        else
            bad "一条命令入网（无人工审批）" "日志未出现已入网"
        fi
        if [ -f "$CJOINER/device.json" ]; then
            ok "入网时自动创建了设备身份"
        else
            bad "入网时自动创建了设备身份" "缺少 device.json"
        fi
        if wait_log "$TMP/cred-anchor.log" "enrolled device" 10; then
            ok "锚点记录了委派签发的成员"
        else
            bad "锚点记录了委派签发的成员" "锚点日志未出现 enrolled device"
        fi
        # The roster must show the device as delegator-signed, and the
        # delegation must be on record (otherwise other members drop it).
        if python3 - "$COWNER/members.json" <<'PY' >/dev/null 2>&1
import json, sys
m = json.load(open(sys.argv[1]))
dels = m.get("delegations") or {}
assert dels, "no delegation recorded"
assert any((rec.get("cert") or {}).get("signer_pub") for rec in (m.get("members") or {}).values()), "no delegated member"
PY
        then
            ok "名册里有委派记录与委派签名的成员"
        else
            bad "名册里有委派记录与委派签名的成员" "名册内容不符合预期"
        fi
    else
        bad "锚点启动" "锚点未在 5s 内就绪"
        cat "$TMP/cred-anchor.log"
    fi
    kill "$ANCHOR_PID" 2>/dev/null
    wait "$ANCHOR_PID" 2>/dev/null
else
    bad "锚点身份就绪" "account show 未输出 pubkey.hex (init/account 步骤失败)"
fi

# Extra layer, kept as an optional additional step: the Go integration test
# exercises the enrollment handler with a test-only transport fixture the
# child processes above cannot inherit. It must not REPLACE the independent
# CLI acceptance above — it complements it.
CRED_TEST_LOG="$TMP/credential-go-test.log"
if ( cd "$ROOT" && go test ./internal/cli -run '^TestJoinWithCredentialAdmitsDevice$' -count=1 > "$CRED_TEST_LOG" 2>&1 ); then
    ok "Go integration test（附加检查）"
else
    bad "Go integration test（附加检查）" "测试失败"
    cat "$CRED_TEST_LOG"
fi

# ---------------------------------------------------------------
section "12. 端到端: 远程执行 (cmesh exec)"
# A member runs a program on another member and gets stdout, stderr and the
# exit code back. The real CLI child processes again, on the shape section 11
# uses: a cmeshtest build, a credential, a one-command join.
#
# The program the far side runs is cmesh itself — it exists wherever this
# script runs, and its output is known.
#
# --no-exec is checked at the two places a DIRECT command can reach a member:
# the anchor's own listener, and the listener of a member that joined with
# --listen. The third place, a relayed session through a trunk, is pinned by
# TestExecOverATrunk and TestExecIsRefusedOverATrunkByANoExecMember in
# internal/cli, with the same real binary.
EXECPASS="e2e-exec-passphrase"

# exec_start_anchor STATE_DIR LOG [flags…] — starts one anchor on a fresh
# port and leaves EPORT, EANCHOR_PID and EPUB set. Returns 1 if the anchor
# never answers /healthz.
exec_start_anchor() {
    local state="$1" log="$2"
    shift 2
    EPORT=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1]);s.close()')
    "$BIN" init --state "$state" --passphrase "$EXECPASS" >/dev/null 2>&1
    "$BIN" account create --state "$state" --passphrase "$EXECPASS" >/dev/null 2>&1
    "$BIN" account device-add --state "$state" --device-passphrase "$EXECPASS" --account-passphrase "$EXECPASS" >/dev/null 2>&1
    EPUB=$("$BIN" account show --state "$state" --account-passphrase "$EXECPASS" 2>/dev/null | sed -n 's/^pubkey.hex //p')
    "$BIN" serve-discovery --state "$state" --addr "127.0.0.1:$EPORT" --announce "127.0.0.1:$EPORT" \
        --account-pub "$EPUB" --device-passphrase "$EXECPASS" "$@" > "$log" 2>&1 &
    EANCHOR_PID=$!
    EXEC_PIDS="$EXEC_PIDS $EANCHOR_PID"
    # Twenty seconds, the same budget as the relay's health check.
    local i
    for i in $(seq 1 200); do
        if curl -sf "http://127.0.0.1:$EPORT/healthz" >/dev/null 2>&1; then return 0; fi
        sleep 0.1
    done
    return 1
}

# exec_until_rc WANT_RC STATE_DIR DEVICE_ID PROGRAM… — runs the command until
# it exits with WANT_RC. A member that just joined is not in the caller's
# verified view for a moment, so the first attempts are allowed to miss. The
# last attempt's streams are left in exec-out.txt / exec-err.txt.
exec_until_rc() {
    local want="$1" state="$2" device="$3"
    shift 3
    local i rc
    rc=1
    for i in $(seq 1 20); do
        "$BIN" exec --state "$state" --device-passphrase "$EXECPASS" "$device" -- "$@" \
            > "$TMP/exec-out.txt" 2> "$TMP/exec-err.txt"
        rc=$?
        if [ "$rc" = "$want" ]; then return 0; fi
        sleep 0.5
    done
    return 1
}

# exec_anchor_device STATE_DIR — the anchor's device ID, read from a member's
# view while the anchor is the only other member in it.
exec_anchor_device() {
    "$BIN" status --state "$1" --device-passphrase "$EXECPASS" --json 2>/dev/null | python3 -c '
import json, sys
d = json.load(sys.stdin)
me = d["current_device_id"]
others = [m["device_id"] for m in d["members"] if m["device_id"] != me]
print(others[0] if len(others) == 1 else "")'
}

if exec_start_anchor "$TMP/exec-owner" "$TMP/exec-anchor.log"; then
    ok "锚点启动（默认接受远程命令）"
    ECRED=$("$BIN" cred create --state "$TMP/exec-owner" --account-passphrase "$EXECPASS" \
        --disc "$CPHOST:$EPORT" --ttl 1h --max-devices 8 2>/dev/null | tail -1)
    "$BIN" join --state "$TMP/exec-joiner" --device-passphrase "$EXECPASS" --cred "$ECRED" --once --timeout 15s \
        > "$TMP/exec-join.log" 2>&1
    assert_eq "调用方入网" "0" "$?"
    EANCHOR_DEV=$(exec_anchor_device "$TMP/exec-joiner")

    # ① The command runs on the anchor, and what it prints comes back.
    if [ -n "$EANCHOR_DEV" ] && exec_until_rc 0 "$TMP/exec-joiner" "$EANCHOR_DEV" "$BIN" version; then
        ok "在锚点上执行程序"
    else
        bad "在锚点上执行程序" "设备 [$EANCHOR_DEV]，stdout [$(cat "$TMP/exec-out.txt")]，stderr [$(cat "$TMP/exec-err.txt")]"
    fi
    case "$(cat "$TMP/exec-out.txt")" in
        cmesh\ *) ok "远端 stdout 原样返回" ;;
        *) bad "远端 stdout 原样返回" "得到 [$(cat "$TMP/exec-out.txt")]" ;;
    esac

    # ② The program's own exit code is the command's. `cmesh exec` with no
    #    arguments is a usage error THERE, and that is what comes back.
    if exec_until_rc 2 "$TMP/exec-joiner" "$EANCHOR_DEV" "$BIN" exec; then
        ok "远端退出码透传 (2)"
    else
        bad "远端退出码透传 (2)" "stderr [$(cat "$TMP/exec-err.txt")]"
    fi
    if grep -q "usage: cmesh exec" "$TMP/exec-err.txt"; then
        ok "远端 stderr 原样返回"
    else
        bad "远端 stderr 原样返回" "stderr [$(cat "$TMP/exec-err.txt")]"
    fi
    if exec_until_rc 127 "$TMP/exec-joiner" "$EANCHOR_DEV" cmesh-no-such-program-0000; then
        ok "不存在的程序 = 127"
    else
        bad "不存在的程序 = 127" "stderr [$(cat "$TMP/exec-err.txt")]"
    fi

    # ③ The member that was asked keeps a record of who ran what.
    if grep -q "⚡ from" "$TMP/exec-anchor.log"; then
        ok "被执行的一方记录了执行"
    else
        bad "被执行的一方记录了执行" "锚点日志没有执行记录"
    fi

    # ④ A member with a listener of its own is reachable for a direct command.
    "$BIN" join --state "$TMP/exec-target" --device-passphrase "$EXECPASS" --cred "$ECRED" \
        --listen 127.0.0.1:0 --timeout 15s > "$TMP/exec-target.log" 2>&1 &
    ETARGET_PID=$!
    EXEC_PIDS="$EXEC_PIDS $ETARGET_PID"
    if wait_log "$TMP/exec-target.log" "approved: this device is now a member" 20; then
        ok "带监听的成员入网"
    else
        bad "带监听的成员入网" "成员未在 20s 内获批"
    fi
    ETARGET_DEV=$(awk '/\(this device\)/{print $1; exit}' "$TMP/exec-target.log")
    if [ -n "$ETARGET_DEV" ] && exec_until_rc 0 "$TMP/exec-joiner" "$ETARGET_DEV" "$BIN" version; then
        ok "在成员上执行程序（直连）"
    else
        bad "在成员上执行程序（直连）" "设备 [$ETARGET_DEV]，stderr [$(cat "$TMP/exec-err.txt")]"
    fi

    # ⑤ The same member with --no-exec: refused with 126, nothing run, and
    #    the reason names the flag.
    "$BIN" join --state "$TMP/exec-locked" --device-passphrase "$EXECPASS" --cred "$ECRED" \
        --no-exec --listen 127.0.0.1:0 --timeout 15s > "$TMP/exec-locked.log" 2>&1 &
    ELOCKED_PID=$!
    EXEC_PIDS="$EXEC_PIDS $ELOCKED_PID"
    if wait_log "$TMP/exec-locked.log" "approved: this device is now a member" 20; then
        ok "--no-exec 的成员入网"
    else
        bad "--no-exec 的成员入网" "成员未在 20s 内获批"
    fi
    ELOCKED_DEV=$(awk '/\(this device\)/{print $1; exit}' "$TMP/exec-locked.log")
    if [ -n "$ELOCKED_DEV" ] && exec_until_rc 126 "$TMP/exec-joiner" "$ELOCKED_DEV" "$BIN" version; then
        ok "--no-exec 的成员拒绝执行 (126)"
    else
        bad "--no-exec 的成员拒绝执行 (126)" "设备 [$ELOCKED_DEV]，stdout [$(cat "$TMP/exec-out.txt")]，stderr [$(cat "$TMP/exec-err.txt")]"
    fi
    if grep -q -- "--no-exec" "$TMP/exec-err.txt"; then
        ok "拒绝原因点名旗标"
    else
        bad "拒绝原因点名旗标" "stderr [$(cat "$TMP/exec-err.txt")]"
    fi
    if [ ! -s "$TMP/exec-out.txt" ]; then
        ok "被拒绝的请求没有 stdout"
    else
        bad "被拒绝的请求没有 stdout" "stdout [$(cat "$TMP/exec-out.txt")]"
    fi
else
    bad "锚点启动" "锚点未在 20s 内就绪"
    cat "$TMP/exec-anchor.log"
fi

# ⑥ An anchor started with --no-exec refuses too.
if exec_start_anchor "$TMP/exec-noexec-owner" "$TMP/exec-noexec-anchor.log" --no-exec; then
    ok "锚点启动（--no-exec）"
    ENOEXEC_CRED=$("$BIN" cred create --state "$TMP/exec-noexec-owner" --account-passphrase "$EXECPASS" \
        --disc "$CPHOST:$EPORT" --ttl 1h --max-devices 2 2>/dev/null | tail -1)
    "$BIN" join --state "$TMP/exec-noexec-joiner" --device-passphrase "$EXECPASS" --cred "$ENOEXEC_CRED" --once --timeout 15s \
        > "$TMP/exec-noexec-join.log" 2>&1
    assert_eq "--no-exec 锚点的调用方入网" "0" "$?"
    ENOEXEC_DEV=$(exec_anchor_device "$TMP/exec-noexec-joiner")
    if [ -n "$ENOEXEC_DEV" ] && exec_until_rc 126 "$TMP/exec-noexec-joiner" "$ENOEXEC_DEV" "$BIN" version; then
        ok "--no-exec 的锚点拒绝执行 (126)"
    else
        bad "--no-exec 的锚点拒绝执行 (126)" "设备 [$ENOEXEC_DEV]，stdout [$(cat "$TMP/exec-out.txt")]，stderr [$(cat "$TMP/exec-err.txt")]"
    fi
    if grep -q -- "--no-exec" "$TMP/exec-err.txt"; then
        ok "锚点的拒绝原因点名旗标"
    else
        bad "锚点的拒绝原因点名旗标" "stderr [$(cat "$TMP/exec-err.txt")]"
    fi
else
    bad "锚点启动（--no-exec）" "锚点未在 20s 内就绪"
    cat "$TMP/exec-noexec-anchor.log"
fi

for exec_pid in $EXEC_PIDS; do
    kill "$exec_pid" 2>/dev/null
    wait "$exec_pid" 2>/dev/null
done
EXEC_PIDS=""

# ---------------------------------------------------------------
section "13. Web 层: 地球贴图的国界数据"
# The globe draws the country borders from the bundled TopoJSON. The decoder
# is hand-written, and it had a real defect: a negative arc reference was read
# as its absolute value instead of its one's complement, so every ring that
# walks a shared border backwards stitched a stranger's arc into itself — 138
# of 1629 rings were left open, and the globe showed straight chords across
# the oceans where coastlines should be.
#
# The check runs the decoder on Node against the bundled data and asserts that
# every ring closes. It needs node and the web sources; without them it says
# so instead of passing silently.
if command -v node >/dev/null 2>&1; then
    TOPO_CHECK_LOG="$TMP/topojson-check.log"
    if ( cd "$ROOT" && node web/scripts/topojson.check.mjs > "$TOPO_CHECK_LOG" 2>&1 ); then
        ok "国界解码：每个环都闭合"
    else
        bad "国界解码：每个环都闭合" "见 $TOPO_CHECK_LOG"
        cat "$TOPO_CHECK_LOG"
    fi
else
    bad "国界解码：每个环都闭合" "没有 node，跳过等于没检查"
fi

# ---------------------------------------------------------------
section "结果"
printf '通过 %d, 失败 %d\n' "$PASS" "$FAIL"
if [ "$FAIL" -ne 0 ]; then
    printf '\n失败项:%s\n' "$FAILED_NAMES"
    exit 1
fi
printf '\033[32m全部通过\033[0m\n'
exit 0

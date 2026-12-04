#!/bin/zsh
set -eu
cd "$(dirname "$0")"

DEST="$HOME/Library/Application Support/DJOneHub"
RUNTIME="$DEST/runtime"
NOTIFIER_DIR="$DEST/notifier"
AGENTS="$HOME/Library/LaunchAgents"
UID_NUM=$(id -u)

echo "DJOneHub 一键安装"
echo "安装目录：$DEST"
echo

# Validate the release layout before changing an existing installation.
for required in ./djonehub/bin/djonehub-macos ./djonehub/lib/libusb-1.0.0.dylib ./DJOneHubNotifier.app/Contents/MacOS/DJOneHubNotifier; do
  if [ ! -f "$required" ]; then
    echo "安装包不完整，请完整解压后再安装。缺少 $required" >&2
    exit 1
  fi
done

# 1. 停止旧的服务与通知助手
launchctl bootout "gui/$UID_NUM/com.jamie.djonehub" >/dev/null 2>&1 || true
launchctl bootout "gui/$UID_NUM/com.jamie.djonehub-notifier" >/dev/null 2>&1 || true

# Keep rollback copies of existing host software. Personal module data stays
# in the application's data directory and is never copied into a release.
if [ -d "$RUNTIME" ] || [ -d "$NOTIFIER_DIR/DJOneHubNotifier.app" ]; then
  BACKUP="$DEST/install-backups/$(date +%Y%m%d-%H%M%S)-$$"
  mkdir -p "$BACKUP"
  if [ -d "$RUNTIME" ]; then
    ditto -c -k --keepParent "$RUNTIME" "$BACKUP/runtime.zip"
  fi
  if [ -d "$NOTIFIER_DIR/DJOneHubNotifier.app" ]; then
    ditto -c -k --keepParent "$NOTIFIER_DIR/DJOneHubNotifier.app" "$BACKUP/DJOneHubNotifier.zip"
  fi
  echo "上一版本已备份到 $BACKUP"
fi

# 2. 复制主程序与运行库
rm -rf "$RUNTIME"
mkdir -p "$RUNTIME"
ditto --norsrc --noextattr --noqtn --noacl ./djonehub "$RUNTIME"
chmod 755 "$RUNTIME/djonehub" "$RUNTIME/bin/djonehub-macos" "$RUNTIME/lib/libusb-1.0.0.dylib"

# 3. 复制通知助手
mkdir -p "$NOTIFIER_DIR"
rm -rf "$NOTIFIER_DIR/DJOneHubNotifier.app"
ditto --norsrc --noextattr --noqtn --noacl ./DJOneHubNotifier.app "$NOTIFIER_DIR/DJOneHubNotifier.app"

# 4. 注册开机自启
mkdir -p "$AGENTS" "$HOME/Library/Logs/DJOneHub"
cat > "$AGENTS/com.jamie.djonehub.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>com.jamie.djonehub</string>
  <key>ProgramArguments</key>
  <array>
    <string>$RUNTIME/bin/djonehub-macos</string>
    <string>-listen</string>
    <string>127.0.0.1:7575</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>ThrottleInterval</key>
  <integer>5</integer>
  <key>ProcessType</key>
  <string>Background</string>
  <key>StandardOutPath</key>
  <string>$HOME/Library/Logs/DJOneHub/launchd.log</string>
  <key>StandardErrorPath</key>
  <string>$HOME/Library/Logs/DJOneHub/launchd.log</string>
  <key>WorkingDirectory</key>
  <string>$RUNTIME</string>
</dict>
</plist>
EOF

cat > "$AGENTS/com.jamie.djonehub-notifier.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>com.jamie.djonehub-notifier</string>
  <key>ProgramArguments</key>
  <array>
    <string>$NOTIFIER_DIR/DJOneHubNotifier.app/Contents/MacOS/DJOneHubNotifier</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>ProcessType</key>
  <string>Interactive</string>
  <key>ThrottleInterval</key>
  <integer>10</integer>
  <key>StandardOutPath</key>
  <string>$HOME/Library/Logs/DJOneHub/notifier.log</string>
  <key>StandardErrorPath</key>
  <string>$HOME/Library/Logs/DJOneHub/notifier.log</string>
</dict>
</plist>
EOF

launchctl bootstrap "gui/$UID_NUM" "$AGENTS/com.jamie.djonehub.plist"
launchctl bootstrap "gui/$UID_NUM" "$AGENTS/com.jamie.djonehub-notifier.plist"

# 5. 等待本机服务并打开原生 App
printf '正在启动 DJOneHub'
ok=0
for i in {1..50}; do
  if curl -fsS --max-time 1 http://127.0.0.1:7575/ >/dev/null 2>&1; then ok=1; break; fi
  sleep 0.2
done
if [ "$ok" = 1 ]; then
  echo "，本机服务已就绪。"
  open "$NOTIFIER_DIR/DJOneHubNotifier.app" --args --show-window
else
  echo "，未能就绪，请查看 $HOME/Library/Logs/DJOneHub/launchd.log"
fi
echo "安装完成：登录后自动启动；4G、短信与通话设置请在 DJOneHub App 中调整。"
echo
sleep 1

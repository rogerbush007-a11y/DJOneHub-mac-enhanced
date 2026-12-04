#!/bin/sh
set -eu

ROOT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
APP_VERSION=$(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' "$ROOT_DIR/macos/DJOneHubNotifier/Info.plist")
VERSION=${1:-v${APP_VERSION}-intel}
case "$VERSION" in *[!a-zA-Z0-9._-]*|"") echo "Invalid version label" >&2; exit 1 ;; esac
if [ "$(uname -m)" != x86_64 ]; then
  echo "Run this script on an Intel Mac." >&2
  exit 1
fi
for command in go xcrun make curl codesign ditto python3; do
  command -v "$command" >/dev/null 2>&1 || { echo "Missing tool: $command" >&2; exit 1; }
done
BUILD_ROOT="${DJONEHUB_BUILD_ROOT:-${TMPDIR:-/tmp}/djonehub-intel-build}"
NAME="DJOneHub-macOS-x86_64-${VERSION}"
STAGE="${ROOT_DIR}/dist/${NAME}"
LIBUSB_VERSION=1.0.30
LIBUSB_SHA256=fea36f34f9156400209595e300840767ab1a385ede1dc7ee893015aea9c6dbaf
ARCHIVE="${BUILD_ROOT}/libusb-${LIBUSB_VERSION}.tar.bz2"
LIBUSB_SOURCE="${BUILD_ROOT}/libusb-source"
LIBUSB_PREFIX="${BUILD_ROOT}/libusb-prefix"
mkdir -p "$BUILD_ROOT" "${ROOT_DIR}/dist"
if [ ! -f "$ARCHIVE" ]; then
  curl -fL --retry 2 "https://github.com/libusb/libusb/releases/download/v${LIBUSB_VERSION}/libusb-${LIBUSB_VERSION}.tar.bz2" -o "$ARCHIVE"
fi
printf '%s  %s\n' "$LIBUSB_SHA256" "$ARCHIVE" | shasum -a 256 -c
mkdir -p "$LIBUSB_SOURCE" "$LIBUSB_PREFIX" "$BUILD_ROOT/clang-cache" "$BUILD_ROOT/swiftpm-cache"
tar -xjf "$ARCHIVE" -C "$LIBUSB_SOURCE" --strip-components=1
export MACOSX_DEPLOYMENT_TARGET=13.0
export CLANG_MODULE_CACHE_PATH="$BUILD_ROOT/clang-cache"
export SWIFTPM_MODULECACHE_OVERRIDE="$BUILD_ROOT/clang-cache"
export SWIFTPM_CUSTOM_CACHE_PATH="$BUILD_ROOT/swiftpm-cache"
(
  cd "$LIBUSB_SOURCE"
  ./configure --prefix="$LIBUSB_PREFIX" --disable-static --enable-shared --disable-dependency-tracking
  # Keep binaries usable on macOS 13 when compiling against a newer SDK.
  sed -i '' 's/#define HAVE_PIPE2 1/\/\* #undef HAVE_PIPE2 \*\//' config.h
  make -j 4
  make install
)
mkdir -p "$BUILD_ROOT/pkg-shim"
cat > "$BUILD_ROOT/pkg-shim/pkg-config" <<EOF
#!/bin/sh
case "\$*" in
  *--cflags*libusb-1.0*) printf '%s\\n' '-I${LIBUSB_PREFIX}/include/libusb-1.0' ;;
  *--libs*libusb-1.0*) printf '%s\\n' '-L${LIBUSB_PREFIX}/lib -lusb-1.0' ;;
  *) exit 1 ;;
esac
EOF
chmod 755 "$BUILD_ROOT/pkg-shim/pkg-config"
if [ -e "$STAGE" ]; then
  echo "Output already exists: $STAGE. Choose another version label or move the old output." >&2
  exit 1
fi
mkdir -p "$STAGE/djonehub/bin" "$STAGE/djonehub/lib" "$STAGE/djonehub/licenses" "$STAGE/scripts"
export GOCACHE="${GOCACHE:-$BUILD_ROOT/go-cache}"
export PKG_CONFIG="$BUILD_ROOT/pkg-shim/pkg-config"
(
  cd "$ROOT_DIR"
  CGO_ENABLED=1 GOOS=darwin GOARCH=amd64 go build -p 4 -trimpath -buildvcs=false -o "$STAGE/djonehub/bin/djonehub-macos" ./cmd/djonehub-macos
)
cp "$LIBUSB_PREFIX/lib/libusb-1.0.0.dylib" "$STAGE/djonehub/lib/"
install_name_tool -id '@executable_path/../lib/libusb-1.0.0.dylib' "$STAGE/djonehub/lib/libusb-1.0.0.dylib"
install_name_tool -change "$LIBUSB_PREFIX/lib/libusb-1.0.0.dylib" '@executable_path/../lib/libusb-1.0.0.dylib' "$STAGE/djonehub/bin/djonehub-macos"
cp "$LIBUSB_SOURCE/COPYING" "$STAGE/djonehub/licenses/libusb-COPYING"
cp "$ROOT_DIR/packaging/djonehub" "$ROOT_DIR/packaging/install" "$STAGE/djonehub/"
cp "$ROOT_DIR/LICENSE" "$ROOT_DIR/THIRD_PARTY_NOTICES.md" "$STAGE/djonehub/"
cp "$ROOT_DIR/README.md" "$STAGE/README.md"
mkdir -p "$STAGE/docs"
cp "$ROOT_DIR/docs/INTEL-MAC-GUIDE.md" "$ROOT_DIR/docs/INTEL-MAC-CHANGES.md" "$ROOT_DIR/docs/INTEL-MAC-VALIDATION.md" "$ROOT_DIR/docs/UPSTREAM-README-v1.2.9.md" "$STAGE/docs/"
cp "$ROOT_DIR/scripts/enable-qdc507-voice.py" "$STAGE/scripts/"
cp "$ROOT_DIR/scripts/dmg/安装 DJOneHub.command" "$ROOT_DIR/scripts/dmg/卸载 DJOneHub.command" "$STAGE/"
APP="$STAGE/DJOneHubNotifier.app"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
(
  cd "$ROOT_DIR/macos/DJOneHubNotifier"
  xcrun swift build --disable-sandbox -c release --scratch-path "$BUILD_ROOT/swift-build" --cache-path "$BUILD_ROOT/swiftpm-cache" --manifest-cache local -j 4
)
cp "$BUILD_ROOT/swift-build/release/DJOneHubNotifier" "$APP/Contents/MacOS/"
# Swift debug information can embed the local source checkout path.
strip -S -x "$APP/Contents/MacOS/DJOneHubNotifier"
cp "$ROOT_DIR/macos/DJOneHubNotifier/Info.plist" "$APP/Contents/Info.plist"
cp "$ROOT_DIR/macos/DJOneHubNotifier/Resources/AppIcon.icns" "$APP/Contents/Resources/"
for binary in "$STAGE/djonehub/lib/libusb-1.0.0.dylib" "$STAGE/djonehub/bin/djonehub-macos"; do
  codesign --force --sign - "$binary"
  codesign --verify --strict "$binary"
done
codesign --force --deep --sign - "$APP"
codesign --verify --deep --strict "$APP"
"$APP/Contents/MacOS/DJOneHubNotifier" --self-test
for binary in "$APP/Contents/MacOS/DJOneHubNotifier" "$STAGE/djonehub/bin/djonehub-macos" "$STAGE/djonehub/lib/libusb-1.0.0.dylib"; do
  lipo "$binary" -verify_arch x86_64
  if otool -L "$binary" | sed '1d' | grep -E '/(private/tmp|opt/homebrew|usr/local|Cellar)/' >/dev/null; then
    echo "Build contains a nonportable dependency: $binary" >&2
    exit 1
  fi
done
if find "$STAGE" -type f \( -name '*.ko' -o -name '*.armv7' \) | grep -q .; then
  echo "Unexpected module runtime binary in package." >&2
  exit 1
fi
chmod 755 "$STAGE/安装 DJOneHub.command" "$STAGE/卸载 DJOneHub.command"
ditto -c -k --keepParent --norsrc --noextattr --noqtn --noacl "$STAGE" "$STAGE.zip"
(cd "$ROOT_DIR/dist" && shasum -a 256 "$NAME.zip" > "$NAME.zip.sha256")
printf 'Built %s.zip\n' "$STAGE"

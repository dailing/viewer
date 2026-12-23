# 本机 Android 15 模拟器运行手册

本机 Phone 集成使用一个固定 AVD：`viewer-pixel7-api35`。它提供 Android 15（API 35）、Pixel 7、x86_64 Google APIs system image；不依赖 Android Studio、scrcpy、手机端 App 或 Chrome。

## 固定资源

- AVD：`~/.android/avd/viewer-pixel7-api35.avd/`，4 vCPU、4096 MiB RAM、10 GiB data partition。
- SDK：`~/Android/Sdk/`，使用 `platform-tools`、`emulator`、`platforms;android-35` 和 `system-images;android-35;google_apis;x86_64`。
- 启动入口：`~/Android/run-viewer-emulator`。固定使用端口 5554、无窗口、无音频、无启动动画，软件图形渲染，摄像头关闭。
- systemd 用户服务：`~/.config/systemd/user/viewer-android-emulator.service`，已加入 `default.target`；用户 lingering 开启时可在未登录会话中运行。
- ADB serial 固定为 `emulator-5554`，Phone 按 serial 哈希生成稳定 `dv_` ID，不通过 API 创建第二台设备。

启动脚本在当前会话无权访问 `/dev/kvm` 时通过 `sg kvm` 重新执行自身；手动启动和 systemd 因而共用同一入口。用户已加入 `kvm` 组后，新登录会话可直接访问 KVM。

## 服务操作

```bash
systemctl --user status viewer-android-emulator.service
systemctl --user restart viewer-android-emulator.service
systemctl --user stop viewer-android-emulator.service
systemctl --user start viewer-android-emulator.service
journalctl --user -u viewer-android-emulator.service -n 100 --no-pager
```

启用或停用开机启动：

```bash
systemctl --user enable viewer-android-emulator.service
systemctl --user disable viewer-android-emulator.service
loginctl show-user "$USER" -p Linger
```

检查启动是否完成以及 Phone 是否重新发现设备：

```bash
export PATH="$HOME/Android/Sdk/platform-tools:$PATH"
adb devices -l
adb -s emulator-5554 shell getprop sys.boot_completed
curl --fail http://127.0.0.1:18741/health
```

`sys.boot_completed` 应返回 `1`。模拟器重启后 Phone 的固定设备条目会短暂显示 offline，ADB 恢复后自动回到 online，不需要重启 Viewer 或 Phone 插件。

## 首次重建

仅在 AVD 或 SDK 缺失时重建；日常使用不重新创建 AVD，以免更换设备数据或稳定身份。

```bash
export ANDROID_SDK_ROOT="$HOME/Android/Sdk"
export ANDROID_HOME="$ANDROID_SDK_ROOT"
export PATH="$ANDROID_SDK_ROOT/platform-tools:$PATH"
SDK_MANAGER="$ANDROID_SDK_ROOT/cmdline-tools/latest/bin/sdkmanager"
AVD_MANAGER="$ANDROID_SDK_ROOT/cmdline-tools/latest/bin/avdmanager"

"$SDK_MANAGER" \
  'platform-tools' 'emulator' 'platforms;android-35' \
  'system-images;android-35;google_apis;x86_64'
"$AVD_MANAGER" create avd \
  --name viewer-pixel7-api35 \
  --package 'system-images;android-35;google_apis;x86_64' \
  --device pixel_7
```

创建后恢复上述固定资源配置，再执行 `systemctl --user enable --now viewer-android-emulator.service`。Phone 插件本身仍由 Viewer 插件管理器托管；此服务只负责 Android 模拟器，不替代也不操作 `viewer.service`。

// yakushiin_player
// 版本检测与更新服务：检查 GitHub Release，按当前平台匹配安装包，支持代理前缀。

import 'dart:ffi';
import 'dart:io';

import 'package:dio/dio.dart';
import 'package:flutter/services.dart';
import 'package:hive_ce/hive.dart';
import 'package:yakushiin_player/model/yakushiin_logger.dart';

/// 当前版本（与 pubspec.yaml version 保持一致：1.0.6+7）
const String appVersion = '1.0.6+7';

/// GitHub 仓库（来自 git remote origin）
const String updaterRepo = 'luckykeeper/yakushiin_player';

const String _apiPath = 'repos/$updaterRepo/releases/latest';
const String _releasePage = 'https://github.com/$updaterRepo/releases';
const String _updaterBoxName = 'app_updater';
const String _proxyPrefixKey = 'proxy_prefix';

class ReleaseInfo {
  final String version;
  final String notes;
  final String pageUrl;
  final String? assetUrl;
  final String? assetName;

  const ReleaseInfo({
    required this.version,
    required this.notes,
    required this.pageUrl,
    this.assetUrl,
    this.assetName,
  });

  bool get hasAsset => assetUrl != null && assetUrl!.isNotEmpty;
}

class AppUpdater {
  AppUpdater._();
  static final AppUpdater instance = AppUpdater._();

  final Dio _dio = Dio(
    BaseOptions(
      connectTimeout: const Duration(seconds: 15),
      receiveTimeout: const Duration(seconds: 20),
    ),
  );

  Box<String>? _box;
  Future<Box<String>> _openBox() async {
    _box ??= await Hive.openBox<String>(_updaterBoxName);
    return _box!;
  }

  Future<String> getProxyPrefix() async {
    try {
      return (await _openBox()).get(_proxyPrefixKey) ?? '';
    } catch (e) {
      yakushiinLogger.w('读取更新代理前缀失败: $e');
      return '';
    }
  }

  Future<void> setProxyPrefix(String value) async {
    final prefix = value.trim();
    await (await _openBox()).put(_proxyPrefixKey, prefix);
  }

  String _withProxy(String url, String prefix) {
    final p = prefix.trim();
    if (p.isEmpty) return url;
    return p.endsWith('/') ? '$p$url' : '$p/$url';
  }

  /// 检查最新 Release。prefix 为空则直连 GitHub，否则走代理前缀。
  Future<ReleaseInfo> checkLatest({String prefix = ''}) async {
    final apiUrl = _withProxy('https://api.github.com/$_apiPath', prefix);
    final resp = await _dio.get<dynamic>(
      apiUrl,
      options: Options(headers: {'Accept': 'application/vnd.github+json'}),
    );
    final data = resp.data;
    if (data is! Map<String, dynamic>) {
      throw const FormatException('Release 响应格式无效');
    }
    final tag = (data['tag_name'] as String?) ?? '';
    final version = tag.startsWith('v') ? tag.substring(1) : tag;
    final notes = (data['body'] as String?) ?? '';
    final pageUrl = (data['html_url'] as String?) ?? _releasePage;

    final assets = (data['assets'] as List?) ?? const [];
    String? assetUrl;
    String? assetName;
    for (final raw in assets) {
      if (raw is! Map<String, dynamic>) continue;
      final name = (raw['name'] as String?) ?? '';
      if (!_matchesCurrentPlatform(name)) continue;
      final url = (raw['browser_download_url'] as String?) ?? '';
      if (url.isEmpty) continue;
      assetUrl = _withProxy(url, prefix);
      assetName = name;
      break;
    }
    return ReleaseInfo(
      version: version,
      notes: notes,
      pageUrl: _withProxy(pageUrl, prefix),
      assetUrl: assetUrl,
      assetName: assetName,
    );
  }

  /// 当前 CPU 架构标记的短名（x64 / arm64），用于匹配对应平台的更新包。
  String get _archTag {
    final abi = Abi.current();
    switch (abi) {
      case Abi.windowsArm64:
      case Abi.androidArm64:
      case Abi.macosArm64:
      case Abi.linuxArm64:
        return 'arm64';
      case Abi.windowsX64:
      case Abi.androidX64:
      case Abi.macosX64:
      case Abi.linuxX64:
        return 'x64';
      default:
        return 'x64';
    }
  }

  bool _matchesCurrentPlatform(String name) {
    final lower = name.toLowerCase();
    final arch = _archTag;
    if (Platform.isAndroid) {
      return lower.endsWith('-android.apk') ||
          (lower.contains('-android') && lower.endsWith('.apk'));
    }
    if (Platform.isWindows) {
      return lower.contains('-windows-$arch') && lower.endsWith('.zip');
    }
    if (Platform.isMacOS) {
      return lower.contains('-macos-$arch') && lower.endsWith('.zip');
    }
    if (Platform.isLinux) {
      return lower.contains('-linux-$arch') && lower.endsWith('.tar.gz');
    }
    return false;
  }

  /// 比较版本：有更新返回 true。
  /// tag 格式 v主.次.补.build ↔ pubspec 主.次.补+build，
  /// 因此 +build 必须作为第 4 段数字保留，否则当前版本会被误判为有更新。
  bool isNewer(String latest, String current) {
    List<int> parse(String v) {
      var s = v.trim();
      if (s.startsWith('v')) s = s.substring(1);
      return s
          .split(RegExp(r'[.\-_+]'))
          .map((p) => int.tryParse(p) ?? 0)
          .toList();
    }

    final a = parse(latest);
    final b = parse(current);
    final n = a.length > b.length ? a.length : b.length;
    for (int i = 0; i < n; i++) {
      final av = i < a.length ? a[i] : 0;
      final bv = i < b.length ? b[i] : 0;
      if (av > bv) return true;
      if (av < bv) return false;
    }
    return false;
  }

  /// 下载更新包到目标路径，返回下载文件路径。
  Future<String> download(ReleaseInfo info, Directory targetDir) async {
    if (!info.hasAsset) {
      throw StateError('当前平台没有可用的更新包');
    }
    final fileName = info.assetName ?? 'update.bin';
    await targetDir.create(recursive: true);
    final savePath = '${targetDir.path}${Platform.pathSeparator}$fileName';
    yakushiinLogger.i('开始下载更新包: ${info.assetUrl} -> $savePath');
    await _dio.download(
      info.assetUrl!,
      savePath,
      onReceiveProgress: (received, total) {
        if (total > 0 && received % (10 * 1024 * 1024) < 1024 * 1024) {
          yakushiinLogger.d(
            '更新包下载进度: ${(received / total * 100).toStringAsFixed(0)}%',
          );
        }
      },
    );
    return savePath;
  }

  /// 自动更新：生成一个独立于程序目录的更新脚本，脚本等待主程序退出后
  /// 用新包替换程序文件并重启，随后主程序主动退出。参考 animeko 与
  /// desktop_updater 的"暂存-替换-重启"思路，适配本项目的绿色目录产物。
  /// - Android：通过 MethodChannel 交给原生安装 APK
  /// - Windows：bat 脚本解压 zip 并覆盖程序目录后重启 exe
  /// - macOS：sh 脚本解压 zip，替换 .app 后 open
  /// - Linux：sh 脚本解压 tar.gz，覆盖程序目录后重启可执行文件
  /// - iOS：不支持静默安装，由调用方打开 Release 页面
  Future<void> install(String filePath, {String? targetDir}) async {
    if (Platform.isAndroid) {
      const channel = MethodChannel('yakushiin/updater');
      await channel.invokeMethod<bool>('installApk', {'path': filePath});
      return;
    }
    if (Platform.isWindows) {
      await _installWindows(filePath, targetDir);
      return;
    }
    if (Platform.isMacOS) {
      await _installMacOS(filePath, targetDir);
      return;
    }
    if (Platform.isLinux) {
      await _installLinux(filePath, targetDir);
      return;
    }
    throw UnsupportedError('当前平台不支持自动安装');
  }

  /// 程序目录：外部传入优先，否则取可执行文件所在目录。
  String _appDir(String? targetDir) {
    if (targetDir != null && targetDir.isNotEmpty) return targetDir;
    final exe = File(Platform.resolvedExecutable).parent.path;
    return exe;
  }

  /// 脚本放在系统临时目录，避免被更新过程覆盖。脚本启动后主程序 exit。
  Future<void> _launchUpdaterScript(String content, String fileName) async {
    final temp = Directory.systemTemp;
    final script = File('${temp.path}${Platform.pathSeparator}$fileName');
    await script.writeAsString(content);
    if (Platform.isWindows) {
      // 用 cmd /c start 启动，确保更新脚本脱离父进程；
      // 直接 Process.start(powershell, detached) 在父进程 exit(0) 时可能被连带终止。
      final psArgs =
          '-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File "${script.path}"';
      await Process.start('cmd', [
        '/c',
        'start',
        '',
        '/b',
        'powershell.exe',
        psArgs,
      ], mode: ProcessStartMode.detached);
    } else {
      await Process.start('sh', [script.path], mode: ProcessStartMode.detached);
    }
    yakushiinLogger.i('更新脚本已启动: ${script.path}');
  }

  Future<void> _installWindows(String package, String? targetDir) async {
    final app = _appDir(targetDir);
    final exeName =
        Platform.resolvedExecutable.split(Platform.pathSeparator).last;
    final procName = exeName.replaceAll(
      RegExp(r'\.exe$', caseSensitive: false),
      '',
    );
    final logFile =
        '${Directory.systemTemp.path}${Platform.pathSeparator}yakushiin_update.log';
    final script = '''
\$ErrorActionPreference = "Stop"
\$log = "$logFile"
function Log(\$m) { Add-Content -Path \$log -Value "\$(Get-Date -Format o) \$m" -Encoding UTF8 }
try {
  Log "update started"
  \$pkg = "$package"
  \$app = "$app"
  \$exeName = "$exeName"
  while (Get-Process -Name "$procName" -ErrorAction SilentlyContinue) { Start-Sleep -Seconds 1 }
  Log "old process exited"
  \$stage = Join-Path \$env:TEMP "yakushiin_update_stage"
  if (Test-Path \$stage) { Remove-Item -Recurse -Force \$stage }
  Expand-Archive -Force -Path \$pkg -DestinationPath \$stage
  \$top = Get-ChildItem -Directory \$stage
  if (\$top.Count -eq 1 -and -not (Get-ChildItem -File \$stage)) { \$src = \$top[0].FullName } else { \$src = \$stage }
  # 顶层程序文件（exe/dll）逐个覆盖；data 目录用 robocopy /MIR 镜像同步其内部文件
  # （Copy-Item 对已存在目录不会递归覆盖内部文件，导致 Dart 代码 flutter_assets 不更新）。
  # 注意：不能对整个 \$app 用 /MIR，否则会删除 dataEngine/music 等用户数据。
  Get-ChildItem -File \$src | ForEach-Object { Copy-Item -Force \$_.FullName (Join-Path \$app \$_.Name) }
  \$srcData = Join-Path \$src "data"
  if (Test-Path \$srcData) {
    \$dstData = Join-Path \$app "data"
    New-Item -ItemType Directory -Force -Path \$dstData | Out-Null
    robocopy \$srcData \$dstData /MIR /R:1 /W:1 /NFL /NDL /NJH /NJS /NP | Out-Null
    if (\$LASTEXITCODE -ge 8) { throw "robocopy data failed with code \$LASTEXITCODE" }
  }
  Log "files updated (exe/dll + data mirrored)"
  Start-Process -FilePath (Join-Path \$app \$exeName)
  Log "new process started"
} catch {
  Log "ERROR: \$(\$_.Exception.Message)"
}
''';
    await _launchUpdaterScript(script, 'yakushiin_windows_update.ps1');
  }

  Future<void> _installMacOS(String package, String? targetDir) async {
    final app = _appDir(targetDir);
    final appBundle = _macAppBundle(app, package);
    final script = '''
#!/bin/sh
APP="$app"
PKG="$package"
APPBUNDLE="$appBundle"
while pgrep -f "\$APP" >/dev/null 2>&1; do sleep 1; done
STAGE="\$TMPDIR/yakushiin_update_stage"
rm -rf "\$STAGE"; mkdir -p "\$STAGE"
unzip -oq "\$PKG" -d "\$STAGE"
for d in "\$STAGE"/*; do
  if [ -d "\$d" ]; then cp -R "\$d"/. "\$APPBUNDLE"/ 2>/dev/null; fi
done
open "\$APPBUNDLE"
''';
    await _launchUpdaterScript(script, 'yakushiin_macos_update.sh');
  }

  String _macAppBundle(String appDir, String package) {
    // 可执行文件位于 xxx.app/Contents/MacOS/ 下，向上两级拿到 .app
    final exe = File(Platform.resolvedExecutable);
    var dir = exe.parent;
    if (dir.path.endsWith('MacOS')) {
      dir = dir.parent.parent;
      if (dir.path.endsWith('Contents')) dir = dir.parent;
    }
    return dir.path;
  }

  Future<void> _installLinux(String package, String? targetDir) async {
    final app = _appDir(targetDir);
    final exeName =
        Platform.resolvedExecutable.split(Platform.pathSeparator).last;
    final script = '''
#!/bin/sh
APP="$app"
PKG="$package"
while pgrep -f "$exeName" >/dev/null 2>&1; do sleep 1; done
STAGE="/tmp/yakushiin_update_stage"
rm -rf "\$STAGE"; mkdir -p "\$STAGE"
tar -xzf "\$PKG" -C "\$STAGE"
# 顶层文件直接覆盖；子目录（如 data）用 cp -R src/. dst/ 递归覆盖内部文件，
# 否则 cp -R src dst 在 dst 已存在时不会替换内部旧文件（Dart 代码不更新）。
for f in "\$STAGE"/*; do
  if [ -d "\$f" ]; then
    dname=\$(basename "\$f")
    mkdir -p "\$APP/\$dname"
    cp -Rf "\$f"/. "\$APP/\$dname"/
  else
    cp -f "\$f" "\$APP"/
  fi
done
chmod +x "\$APP/$exeName" 2>/dev/null
"\$APP/$exeName" >/dev/null 2>&1 &
''';
    await _launchUpdaterScript(script, 'yakushiin_linux_update.sh');
  }
}

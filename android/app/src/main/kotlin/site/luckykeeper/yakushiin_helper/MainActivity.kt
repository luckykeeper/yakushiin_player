package site.luckykeeper.yakushiin_player

import android.content.ComponentName
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import androidx.core.content.FileProvider
import com.ryanheise.audioservice.AudioServiceActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodChannel
import java.io.File

class MainActivity : AudioServiceActivity() {
    companion object {
        private const val DEEP_LINK_CHANNEL =
            "site.luckykeeper.yakushiin_player/deeplink"
        private const val DEEP_LINK_ALIAS =
            "site.luckykeeper.yakushiin_player.DeepLinkAlias"
        private const val P2P_CHANNEL = "noaHandler/p2p"
        private const val UPDATER_CHANNEL = "yakushiin/updater"
        private var p2pCore: site.luckykeeper.noap2p.mobile.Core? = null
    }

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        MethodChannel(
            flutterEngine.dartExecutor.binaryMessenger,
            DEEP_LINK_CHANNEL
        ).setMethodCallHandler { call, result ->
            when (call.method) {
                // 动态启用/禁用 lys:// activity-alias（不重启进程）
                "setDeepLinkEnabled" -> {
                    val enabled = call.arguments as? Boolean ?: false
                    setDeepLinkEnabled(enabled)
                    result.success(null)
                }
                "isDeepLinkEnabled" -> result.success(isDeepLinkEnabled())
                else -> result.notImplemented()
            }
        }
        MethodChannel(
            flutterEngine.dartExecutor.binaryMessenger,
            P2P_CHANNEL
        ).setMethodCallHandler { call, result ->
            try {
                when (call.method) {
                    "start" -> {
                        val args = call.arguments as? Map<*, *> ?: emptyMap<String, Any>()
                        p2pCore?.stop()
                        val core = site.luckykeeper.noap2p.mobile.Core()
                        core.start(
                            args["token"] as? String ?: "",
                            args["apiUrl"] as? String ?: "",
                            args["deviceId"] as? String ?: "",
                            args["deviceName"] as? String ?: "",
                            args["musicDir"] as? String ?: ""
                        )
                        p2pCore = core
                        result.success(true)
                    }
                    "setAllowedMD5s" -> {
                        val json = (call.arguments as? Map<*, *>)?.get("json") as? String ?: "[]"
                        p2pCore?.setAllowedMD5sJSON(json)
                        result.success(true)
                    }
                    "requestFile" -> {
                        val args = call.arguments as? Map<*, *> ?: emptyMap<String, Any>()
                        result.success(
                            p2pCore?.requestFile(
                                args["md5"] as? String ?: "",
                                args["destDir"] as? String ?: ""
                            )
                        )
                    }
                    "status" -> result.success(p2pCore?.statusJSON() ?: "{\"enabled\":false}")
                    "stop" -> {
                        p2pCore?.stop()
                        p2pCore = null
                        result.success(true)
                    }
                    else -> result.notImplemented()
                }
            } catch (e: Exception) {
                result.error("P2P_ERROR", e.message, null)
            }
        }
        MethodChannel(
            flutterEngine.dartExecutor.binaryMessenger,
            UPDATER_CHANNEL
        ).setMethodCallHandler { call, result ->
            try {
                when (call.method) {
                    "installApk" -> {
                        val path = (call.arguments as? Map<*, *>)?.get("path") as? String
                        if (path.isNullOrBlank()) {
                            result.error("UPDATE_ERROR", "APK 路径为空", null)
                            return@setMethodCallHandler
                        }
                        val apk = File(path)
                        if (!apk.exists()) {
                            result.error("UPDATE_ERROR", "APK 文件不存在", null)
                            return@setMethodCallHandler
                        }
                        val uri = FileProvider.getUriForFile(
                            this,
                            "${packageName}.fileprovider",
                            apk
                        )
                        val intent = Intent(Intent.ACTION_VIEW).apply {
                            setDataAndType(uri, "application/vnd.android.package-archive")
                            addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                        }
                        startActivity(intent)
                        result.success(true)
                    }
                    else -> result.notImplemented()
                }
            } catch (e: Exception) {
                result.error("UPDATE_ERROR", e.message, null)
            }
        }
    }

    /**
     * 关闭 Flutter 默认深链接路由解析：
     * lys:// 仅用于把应用带回前台（未打开进首页，已运行保持当前页面），
     * 链接内容不参与路由，避免冷启动直达子页面或热启动重复压入首页。
     */
    override fun shouldHandleDeeplinking(): Boolean = false

    private fun setDeepLinkEnabled(enabled: Boolean) {
        val newState = if (enabled) {
            PackageManager.COMPONENT_ENABLED_STATE_ENABLED
        } else {
            PackageManager.COMPONENT_ENABLED_STATE_DISABLED
        }
        packageManager.setComponentEnabledSetting(
            ComponentName(packageName, DEEP_LINK_ALIAS),
            newState,
            PackageManager.DONT_KILL_APP
        )
    }

    private fun isDeepLinkEnabled(): Boolean {
        val state = packageManager.getComponentEnabledSetting(
            ComponentName(packageName, DEEP_LINK_ALIAS)
        )
        // AndroidManifest 中默认为 disabled，DEFAULT 视为未启用
        return state == PackageManager.COMPONENT_ENABLED_STATE_ENABLED
    }
}


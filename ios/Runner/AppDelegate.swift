import Flutter
import UIKit
import NoaP2P

@main
@objc class AppDelegate: FlutterAppDelegate {
  private var p2pCore: NoaP2PMobileCore?

  override func application(
    _ application: UIApplication,
    didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]?
  ) -> Bool {
    GeneratedPluginRegistrant.register(with: self)
    guard let controller = window?.rootViewController as? FlutterViewController else {
      return super.application(application, didFinishLaunchingWithOptions: launchOptions)
    }
    let channel = FlutterMethodChannel(name: "noaHandler/p2p", binaryMessenger: controller.binaryMessenger)
    channel.setMethodCallHandler { [weak self] call, result in
      do {
        switch call.method {
        case "start":
          let args = call.arguments as? [String: String] ?? [:]
          try? self?.p2pCore?.stop()
          let core = NoaP2PMobileCore()
          try core.start(
            args["token"] ?? "",
            apiURL: args["apiUrl"] ?? "",
            deviceID: args["deviceId"] ?? "",
            deviceName: args["deviceName"] ?? "",
            musicDir: args["musicDir"] ?? ""
          )
          self?.p2pCore = core
          result(true)
        case "setAllowedMD5s":
          let json = (call.arguments as? [String: Any])?["json"] as? String ?? "[]"
          _ = try self?.p2pCore?.setAllowedMD5sJSON(json)
          result(true)
        case "requestFile":
          let args = call.arguments as? [String: String] ?? [:]
          result(try self?.p2pCore?.requestFile(args["md5"] ?? "", destDir: args["destDir"] ?? ""))
        case "status":
          result(self?.p2pCore?.statusJSON() ?? "{\"enabled\":false}")
        case "stop":
          try? self?.p2pCore?.stop()
          self?.p2pCore = nil
          result(true)
        default:
          result(FlutterMethodNotImplemented)
        }
      } catch {
        result(FlutterError(code: "P2P_ERROR", message: error.localizedDescription, details: nil))
      }
    }
    return super.application(application, didFinishLaunchingWithOptions: launchOptions)
  }
}

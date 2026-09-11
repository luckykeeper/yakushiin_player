// yakushiin_player
// @CreateTime    : 2025/03/28 23:52
// @Author        : Luckykeeper
// @Email         : luckykeeper@luckykeeper.site
// @Project       : yakushiin_player

import 'dart:async';
import 'dart:io';

import 'package:bot_toast/bot_toast.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_native_splash/flutter_native_splash.dart';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:font_awesome_flutter/font_awesome_flutter.dart';
import 'package:window_manager/window_manager.dart';
import 'package:yakushiin_player/model/gateway_associate/noa_player_v2_msg.dart';
import 'package:yakushiin_player/model/gateway_associate/noa_player_v2_playlist.dart';
import 'package:yakushiin_player/model/runtime.dart';
import 'package:yakushiin_player/model/yakushiin_logger.dart';
import 'package:yakushiin_player/model/version.dart';
import 'package:yakushiin_player/subfunction/launch_url.dart';
import 'package:yakushiin_player/theme/font.dart';
import 'package:yakushiin_player/yakushiin_widgets/commin_question_dialog.dart';
import 'package:yakushiin_player/yakushiin_widgets/common_error_dialog.dart';
import 'package:yakushiin_player/yakushiin_widgets/sys_info_bar.dart';
import 'package:tray_manager/tray_manager.dart' as tray_manager;

class WelcomePage extends ConsumerStatefulWidget {
  const WelcomePage({super.key});

  @override
  ConsumerState<WelcomePage> createState() => _WelcomePageState();
}

class _WelcomePageState extends ConsumerState<WelcomePage>
    with tray_manager.TrayListener {
  @override
  void initState() {
    super.initState();
    try {
      FlutterNativeSplash.remove();
    } catch (e) {
      debugPrint("FlutterNativeSplash: $e");
    }
    if (yakushiinRuntimeEnvironment.isDesktopPlatform) {
      tray_manager.trayManager.addListener(this);
      _initTray();
    }
  }

  Future<void> _initTray() async {
    await tray_manager.trayManager.setIcon(
      Platform.isWindows
          ? 'assets/images/app_icon.ico'
          : 'assets/images/app_icon.png',
    );
    await tray_manager.trayManager.setToolTip(
      "YakushiinPlayer, 艾玛酱音乐播放器 ${appVersion}_$buildTime | Powered by Luckykeeper",
    );
    tray_manager.Menu menu = tray_manager.Menu(
      items: [
        tray_manager.MenuItem(
          key: 'open_project_page',
          label: 'YakushiinPlayer By Luckykeeper $appVersion',
        ),
        tray_manager.MenuItem.separator(),
        tray_manager.MenuItem(key: 'show_main_window', label: '显示主窗口'),
        tray_manager.MenuItem(key: 'hide_main_window', label: '隐藏主窗口'),
        tray_manager.MenuItem(key: 'exit_app', label: '退出 YakushiinPlayer'),
      ],
    );
    await tray_manager.trayManager.setContextMenu(menu);
  }

  @override
  void dispose() {
    if (yakushiinRuntimeEnvironment.isDesktopPlatform) {
      tray_manager.trayManager.removeListener(this);
    }
    super.dispose();
  }

  Future<Future> _goodByeYuuka() async {
    return showDialog(
      context: context,
      builder: (context) {
        return AlertDialog(
          title: Text("提示", style: styleFontSimkai),
          content: Text("你确定要退出嘛?", style: styleFontSimkai),
          actions: [
            TextButton(
              onPressed: Navigator.of(context).pop,
              child: Text("取消", style: styleFontSimkai),
            ),
            TextButton(
              onPressed: () {
                if (yakushiinRuntimeEnvironment.isDesktopPlatform) {
                  exit(0);
                } else {
                  // https://github.com/flutter/flutter/issues/66631
                  // 以下方法在移动端生效
                  SystemChannels.platform.invokeListMethod(
                    'SystemNavigator.pop',
                  );
                }
              },
              child: Text("确定", style: styleFontSimkai),
            ),
          ],
        );
      },
    );
  }

  @override
  Widget build(BuildContext context) {
    Size scrSize = MediaQuery.of(context).size;
    return Scaffold(
      appBar: AppBar(
        title: GestureDetector(
          child: Row(
            children: [
              Text("Welcome YakushiinPlayer", style: styleFontSimkaiBold),
              Expanded(child: Text("")),
            ],
          ),
          onPanStart: (details) {
            if (yakushiinRuntimeEnvironment.isDesktopPlatform) {
              windowManager.startDragging();
            }
          },
          onDoubleTap: () async {
            if (yakushiinRuntimeEnvironment.isDesktopPlatform) {
              bool isMaximized = await windowManager.isMaximized();
              if (!isMaximized) {
                windowManager.maximize();
              } else {
                windowManager.unmaximize();
              }
            }
          },
        ),
        backgroundColor: Colors.cyan,
      ),
      drawer: SafeArea(
        child: Drawer(
          child: Column(
            mainAxisAlignment: MainAxisAlignment.start,
            children: [
              ListTile(
                leading: const Icon(Icons.sync),
                title: Text("同步", style: styleFontSimkai),
                onTap: () {
                  Navigator.pop(context);
                  Navigator.pushNamed(context, "/syncPlayList");
                },
              ),
              ListTile(
                leading: const Icon(Icons.settings),
                title: Text("设置", style: styleFontSimkai),
                onTap: () {
                  Navigator.pop(context);
                  Navigator.pushNamed(context, "/settings");
                },
              ),
              Flexible(
                child: Container(
                  alignment: Alignment.bottomLeft,
                  child: ListTile(
                    leading: const Icon(Icons.exit_to_app),
                    title: Text("退出", style: styleFontSimkai),
                    onTap: () async {
                      _goodByeYuuka();
                    },
                  ),
                ),
              ),
            ],
          ),
        ),
      ),
      body: ListView(
        children: [
          Column(
            children: [
              const Row(
                children: [
                  Text(
                    "Welcome YakushiinPlayer",
                    style: TextStyle(
                      fontSize: 20,
                      fontFamily: fontSimkaiFamily,
                      fontWeight: FontWeight.bold,
                    ),
                  ),
                ],
              ),
              const Divider(),
              systemInfoBar,
              Column(
                children: [
                  Padding(
                    padding: const EdgeInsets.only(top: 28.0),
                    child: Column(
                      children: [
                        Row(
                          children: [
                            Expanded(
                              child: ElevatedButton(
                                onPressed: () async {
                                  var v2Msg =
                                      await NoaPlayerV2Msg()
                                          .getNoaHandlerVideoListV2();
                                  if (v2Msg.isSuccess) {
                                    List<Widget> playListBtnListWidget = [];
                                    for (
                                      var i = 0;
                                      i < v2Msg.playList!.length;
                                      i++
                                    ) {
                                      var thisList = v2Msg.playList![i];
                                      playListBtnListWidget.add(
                                        ElevatedButton.icon(
                                          onPressed: () async {
                                            for (var music
                                                in thisList.musicList!) {
                                              music.videoMd5 =
                                                  music.videoUrl ?? "";
                                              music.subTitleMd5 =
                                                  music.subTitleUrl ?? "";
                                            }
                                            ref.read(currentPlayList).id =
                                                thisList.id;
                                            ref
                                                .read(currentPlayList)
                                                .musicList = thisList.musicList;
                                            ref
                                                    .read(currentPlayList)
                                                    .playListName =
                                                thisList.playListName;
                                            Navigator.pop(context);
                                            Navigator.pushNamed(
                                              context,
                                              "/yakushiinPlayer",
                                            );
                                          },
                                          label: Text(
                                            "${thisList.playListName}",
                                            style: styleFontSimkaiBold,
                                          ),
                                          icon: Icon(
                                            Icons.playlist_play_rounded,
                                          ),
                                        ),
                                      );
                                      playListBtnListWidget.add(
                                        SizedBox(height: 10),
                                      );
                                    }
                                    commonQuestionDialog(
                                      context,
                                      "网关播放列表获取成功，请选择",
                                      playListBtnListWidget,
                                      "",
                                      "取消播放",
                                      doNotShowCancelText: true,
                                    );
                                  } else {
                                    BotToast.showSimpleNotification(
                                      duration: const Duration(seconds: 2),
                                      hideCloseButton: false,
                                      backgroundColor: Colors.pink[200],
                                      title:
                                          "⛔从网关拉取歌单信息失败！服务器返回：${v2Msg.statusCode} | ${v2Msg.statusMessage}",
                                      titleStyle: styleFontSimkai,
                                    );
                                    commonErrorDialog(
                                      context,
                                      "⛔从网关拉取歌单信息失败！",
                                      "服务器返回：${v2Msg.statusCode} | ${v2Msg.statusMessage}",
                                      "啊这",
                                    );
                                  }
                                },
                                child: Padding(
                                  padding: const EdgeInsets.all(16.0),
                                  child: Text(
                                    "从网关拉取数据在线播放（需要联网登录）",
                                    style: styleFontSimkai,
                                  ),
                                ),
                              ),
                            ),
                          ],
                        ),
                        Container(height: scrSize.height / 60),
                        Row(
                          children: [
                            Expanded(
                              child: ElevatedButton(
                                child: Padding(
                                  padding: const EdgeInsets.all(16.0),
                                  child: Text(
                                    "从本地拉取数据离线播放（需要先同步）",
                                    style: styleFontSimkai,
                                  ),
                                ),
                                onPressed: () async {
                                  if (yakushiinRuntimeEnvironment
                                          .dataEngineForV2PlayList
                                          .length >
                                      0) {
                                    List<Widget> playListBtnListWidget = [];
                                    for (
                                      var i = 0;
                                      i <
                                          yakushiinRuntimeEnvironment
                                              .dataEngineForV2PlayList
                                              .length;
                                      i++
                                    ) {
                                      var thisList = yakushiinRuntimeEnvironment
                                          .dataEngineForV2PlayList
                                          .getAt(i);
                                      if (thisList != null) {
                                        playListBtnListWidget.add(
                                          ElevatedButton.icon(
                                            onPressed: () async {
                                              // 检测本地数据是否被在线会话回写污染（videoMd5 应为 md5 而非 URL）
                                              var urlPollutedCount = 0;
                                              for (var m
                                                  in thisList.musicList ?? []) {
                                                final v = m.videoMd5 ?? "";
                                                if (v.startsWith("http://") ||
                                                    v.startsWith(
                                                      "https://",
                                                    )) {
                                                  urlPollutedCount++;
                                                }
                                              }
                                              if (urlPollutedCount > 0) {
                                                yakushiinLogger.w(
                                                  "本地歌单 ${thisList.playListName} 有 $urlPollutedCount 条数据是 URL（被在线会话回写污染），这些歌曲将走在线播放；重新同步一次即可恢复本地数据",
                                                );
                                              }
                                              ref.read(currentPlayList).id =
                                                  thisList.id;
                                              ref
                                                      .read(currentPlayList)
                                                      .musicList =
                                                  thisList.musicList;
                                              ref
                                                      .read(currentPlayList)
                                                      .playListName =
                                                  thisList.playListName;
                                              Navigator.pop(context);
                                              Navigator.pushNamed(
                                                context,
                                                "/yakushiinPlayer",
                                              );
                                            },
                                            label: Text(
                                              "${thisList.playListName}",
                                              style: styleFontSimkaiBold,
                                            ),
                                            icon: Icon(
                                              Icons.playlist_play_rounded,
                                            ),
                                          ),
                                        );
                                        playListBtnListWidget.add(
                                          SizedBox(height: 10),
                                        );
                                      }
                                    }
                                    commonQuestionDialog(
                                      context,
                                      "本地播放列表获取成功，请选择",
                                      playListBtnListWidget,
                                      "",
                                      "取消播放",
                                      doNotShowCancelText: true,
                                    );
                                  } else {
                                    BotToast.showSimpleNotification(
                                      duration: const Duration(seconds: 2),
                                      hideCloseButton: false,
                                      backgroundColor: Colors.yellow[200],
                                      title: "⚠本地播放列表为空，请先同步",
                                      titleStyle: styleFontSimkai,
                                    );
                                  }
                                  // var result = await NoaHandlerVideoList()
                                  //     .getLocalVideoList();
                                  // if (result.isSuccess) {
                                  //   ref.read(currentPlayList).isSuccess =
                                  //       result.isSuccess;
                                  //   ref.read(currentPlayList).statusCode =
                                  //       result.statusCode;
                                  //   ref.read(currentPlayList).statusString =
                                  //       result.statusString;
                                  //   ref.read(currentPlayList).videoList =
                                  //       result.videoList;

                                  // } else {
                                  //   BotToast.showSimpleNotification(
                                  //       duration: const Duration(seconds: 2),
                                  //       hideCloseButton: false,
                                  //       backgroundColor: Colors.pink[200],
                                  //       title:
                                  //           "⛔获取本地播放列表失败，原因是：${result.statusString}",
                                  //       titleStyle: styleFontLxwk);
                                  // }
                                },
                              ),
                            ),
                          ],
                        ),
                      ],
                    ),
                  ),
                ],
              ),
              Container(height: scrSize.height / 30),
              Builder(
                builder: (context) {
                  if (yakushiinRuntimeEnvironment.isDesktopPlatform) {
                    return Row(
                      mainAxisAlignment: MainAxisAlignment.center,
                      children: [
                        Image.asset(
                          "assets/images/Yakushiin-fit-0.75x.png",
                          width: scrSize.width / 2,
                        ),
                      ],
                    );
                  } else {
                    return Row(
                      mainAxisAlignment: MainAxisAlignment.center,
                      children: [
                        Image.asset(
                          "assets/images/Yakushiin-fit-0.75x.png",
                          width: scrSize.width / 2,
                        ),
                      ],
                    );
                  }
                },
              ),
              Column(
                mainAxisAlignment: MainAxisAlignment.center,
                crossAxisAlignment: CrossAxisAlignment.center,
                children: [
                  Text("↑大小姐可爱捏", style: styleFontSimkai),
                  Container(height: 20),
                  Text(
                    "Welcome YakushiinPlayer, 艾玛酱音乐播放器 ${appVersion}_$buildTime | Powered by Luckykeeper",
                    style: styleFontSimkai,
                  ),
                  Container(height: 20),
                  Row(
                    mainAxisAlignment: MainAxisAlignment.center,
                    children: [
                      Container(width: 20),
                      ElevatedButton.icon(
                        onPressed: () async {
                          try {
                            await launchUrlWithBrowser(
                              "https://github.com/luckykeeper",
                            );
                          } catch (e) {
                            BotToast.showSimpleNotification(
                              duration: const Duration(seconds: 2),
                              hideCloseButton: false,
                              backgroundColor: Colors.pink[300],
                              title: "链接打开失败:$e",
                              titleStyle: styleFontSimkai,
                            );
                          }
                        },
                        label: Text("Github", style: styleFontSimkai),
                        icon: const FaIcon(FontAwesomeIcons.github),
                      ),
                      Container(width: 20),
                      ElevatedButton.icon(
                        onPressed: () async {
                          try {
                            await launchUrlWithBrowser(
                              "https://luckykeeper.site",
                            );
                          } catch (e) {
                            BotToast.showSimpleNotification(
                              duration: const Duration(seconds: 2),
                              hideCloseButton: false,
                              backgroundColor: Colors.pink[300],
                              title: "链接打开失败:$e",
                              titleStyle: styleFontSimkai,
                            );
                          }
                        },
                        label: Text("Blog", style: styleFontSimkai),
                        icon: const FaIcon(FontAwesomeIcons.blog),
                      ),
                    ],
                  ),
                ],
              ),
            ],
          ),
        ],
      ),
    );
  }

  @override
  void onTrayIconMouseDown() {
    windowManager.show();
    windowManager.focus();
  }

  @override
  void onTrayIconRightMouseDown() {
    tray_manager.trayManager.popUpContextMenu();
  }

  @override
  Future<void> onTrayMenuItemClick(tray_manager.MenuItem menuItem) async {
    switch (menuItem.key) {
      case 'open_project_page':
        try {
          await launchUrlWithBrowser(
            "https://github.com/luckykeeper/yakushiin_player",
          );
        } catch (e) {
          BotToast.showSimpleNotification(
            duration: const Duration(seconds: 2),
            hideCloseButton: false,
            backgroundColor: Colors.pink[300],
            title: "链接打开失败:$e",
            titleStyle: styleFontSimkai,
          );
        }
        break;
      case 'show_main_window':
        await windowManager.show();
        await windowManager.focus();
        break;
      case 'hide_main_window':
        await windowManager.hide();
        break;
      case 'exit_app':
        if (yakushiinRuntimeEnvironment.isDesktopPlatform) {
          exit(0);
        }
        break;
    }
  }
}

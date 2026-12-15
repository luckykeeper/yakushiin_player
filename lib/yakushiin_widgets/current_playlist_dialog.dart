// yakushiin_player
// 当前歌单弹窗：顶部支持普通/拼音首字母/拼音全拼/ID/序号实时搜索
//
// 输入性能优化：
// - 拼音索引在后台 isolate 中一次性构建并缓存，输入按键不做任何拼音转换；
// - 输入框本身不随按键重建，仅结果计数与列表区域通过 ValueListenableBuilder 刷新。

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:yakushiin_player/model/gateway_associate/noa_player_v2_music.dart';
import 'package:yakushiin_player/model/gateway_associate/noa_player_v2_playlist.dart';
import 'package:yakushiin_player/subfunction/playlist_search.dart';
import 'package:yakushiin_player/theme/font.dart';

class CurrentPlaylistDialog extends StatefulWidget {
  final NoaPlayerV2PlayList playlist;
  final int currentIndex;
  final void Function(int originalIndex) onSelected;

  const CurrentPlaylistDialog({
    super.key,
    required this.playlist,
    required this.currentIndex,
    required this.onSelected,
  });

  @override
  State<CurrentPlaylistDialog> createState() => _CurrentPlaylistDialogState();
}

class _CurrentPlaylistDialogState extends State<CurrentPlaylistDialog> {
  static const double _buttonHeight = 32.0;
  static const double _gapHeight = 10.0;
  static const double _itemExtent = _buttonHeight + _gapHeight;

  final TextEditingController searchController = TextEditingController();
  final ScrollController scrollController = ScrollController();
  final ValueNotifier<String> queryNotifier = ValueNotifier<String>('');
  final ValueNotifier<bool> pinyinLoadingNotifier = ValueNotifier<bool>(false);
  late final List<NoaPlayerV2Music> _musicList;
  late final ValueNotifier<List<PlaylistSearchEntry>> entriesNotifier;
  late final Listenable resultListenable;

  @override
  void initState() {
    super.initState();
    _musicList = widget.playlist.musicList ?? const <NoaPlayerV2Music>[];

    final cachedKeys = <String, List<String>>{};
    final missingNames = <String>{};
    for (final music in _musicList) {
      final name = music.videoName ?? '';
      final cached = cachedPlaylistPinyinKeys(name);
      if (cached != null) {
        cachedKeys[name] = cached;
      } else if (YakushiinPinyin.hasChinese(name)) {
        missingNames.add(name);
      }
    }

    // 首帧仅构建基础索引（原文/ID/序号）并立即展示，拼音索引在首帧后补齐
    entriesNotifier = ValueNotifier<List<PlaylistSearchEntry>>(
      buildPlaylistSearchEntries(_musicList, pinyinKeysByName: cachedKeys),
    );
    resultListenable = Listenable.merge([
      queryNotifier,
      pinyinLoadingNotifier,
      entriesNotifier,
    ]);

    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      // 自动滚动到当前歌曲（沿用原弹窗行为）
      _scrollToCurrentSong();
      // 延迟到首帧后补齐缺失的拼音索引，避免打开弹窗的帧里启动后台任务
      if (missingNames.isNotEmpty) {
        unawaited(_ensurePinyinIndex(missingNames));
      }
    });
  }

  void _scrollToCurrentSong() {
    if (!mounted || !scrollController.hasClients) return;
    final viewportHeight = scrollController.position.viewportDimension;
    final targetOffset =
        (widget.currentIndex * _itemExtent) - viewportHeight * 0.2;
    final clampedOffset = targetOffset.clamp(
      scrollController.position.minScrollExtent,
      scrollController.position.maxScrollExtent,
    );
    scrollController.jumpTo(clampedOffset);
  }

  Map<String, List<String>> _collectCachedPinyinKeys() {
    final map = <String, List<String>>{};
    for (final music in _musicList) {
      final name = music.videoName ?? '';
      final cached = cachedPlaylistPinyinKeys(name);
      if (cached != null) {
        map[name] = cached;
      }
    }
    return map;
  }

  Future<void> _ensurePinyinIndex(Set<String> names) async {
    pinyinLoadingNotifier.value = true;
    // 与播放页预热共用同一后台批次（若已在预热则等待它完成，不重复转换）
    await ensurePlaylistPinyinKeys(names);
    if (!mounted) return;
    // 仅更新 entriesNotifier，不 setState 重建整个弹窗/输入框
    entriesNotifier.value = buildPlaylistSearchEntries(
      _musicList,
      pinyinKeysByName: _collectCachedPinyinKeys(),
    );
    pinyinLoadingNotifier.value = false;
  }

  @override
  void dispose() {
    queryNotifier.dispose();
    pinyinLoadingNotifier.dispose();
    entriesNotifier.dispose();
    searchController.dispose();
    scrollController.dispose();
    super.dispose();
  }

  List<PlaylistSearchEntry> _filterEntries(
    List<PlaylistSearchEntry> entries,
    String normalizedQuery,
  ) {
    if (normalizedQuery.isEmpty) return entries;
    return entries
        .where((entry) => entry.matchesNormalized(normalizedQuery))
        .toList(growable: false);
  }

  void _onQueryChanged(String value) {
    queryNotifier.value = value;
    // 筛选结果变化后回到顶部，避免沿用旧滚动位置
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || !scrollController.hasClients) return;
      final minExtent = scrollController.position.minScrollExtent;
      if (scrollController.offset != minExtent) {
        scrollController.jumpTo(minExtent);
      }
    });
  }

  void _clearQuery() {
    searchController.clear();
    _onQueryChanged('');
  }

  Widget _buildResultArea(BuildContext context) {
    return AnimatedBuilder(
      animation: resultListenable,
      builder: (context, _) {
        final entries = entriesNotifier.value;
        final normalizedQuery = YakushiinPinyin.normalize(
          queryNotifier.value,
        );
        final hasQuery = normalizedQuery.isNotEmpty;
        final filtered = _filterEntries(entries, normalizedQuery);
        final loading = pinyinLoadingNotifier.value;
        final indexHint = loading ? " · 拼音索引加载中…" : "";
        return Column(
          children: [
            Align(
              alignment: Alignment.centerLeft,
              child: Text(
                hasQuery
                    ? "筛选结果 ${filtered.length}/${entries.length} 首$indexHint"
                    : "共 ${entries.length} 首$indexHint",
                style: styleFontSimkai.copyWith(
                  fontSize: 12,
                  color: Colors.grey,
                ),
              ),
            ),
            const SizedBox(height: 2),
            Expanded(
              child:
                  filtered.isEmpty
                      ? Center(
                        child: Text(
                          loading ? "正在建立拼音索引…" : "未找到匹配的歌曲",
                          style: styleFontSimkai,
                        ),
                      )
                      : ListView.builder(
                        controller: scrollController,
                        itemCount: filtered.length,
                        itemExtent: _itemExtent,
                        itemBuilder: (context, listIndex) {
                          final entry = filtered[listIndex];
                          final originalIndex = entry.originalIndex;
                          final music = _musicList[originalIndex];
                          final isNowPlaying =
                              originalIndex == widget.currentIndex;
                          return Column(
                            children: [
                              SizedBox(
                                height: _buttonHeight,
                                child: ElevatedButton(
                                  style: ButtonStyle(
                                    backgroundColor:
                                        isNowPlaying
                                            ? WidgetStateProperty.all(
                                              Colors.grey[300],
                                            )
                                            : null,
                                    padding: WidgetStateProperty.all(
                                      const EdgeInsets.symmetric(
                                        horizontal: 12,
                                        vertical: 0,
                                      ),
                                    ),
                                  ),
                                  onPressed: () {
                                    widget.onSelected(originalIndex);
                                    Navigator.of(context).pop();
                                  },
                                  child: Row(
                                    children: [
                                      Text(
                                        "${originalIndex + 1}",
                                        style: styleFontSimkai,
                                      ),
                                      const SizedBox(width: 8),
                                      Expanded(
                                        child: Text(
                                          music.videoName ?? '',
                                          style: styleFontSimkai,
                                          maxLines: 1,
                                          overflow: TextOverflow.ellipsis,
                                        ),
                                      ),
                                    ],
                                  ),
                                ),
                              ),
                              const SizedBox(height: _gapHeight),
                            ],
                          );
                        },
                      ),
            ),
          ],
        );
      },
    );
  }

  @override
  Widget build(BuildContext context) {
    final dialogHeight =
        (MediaQuery.sizeOf(context).height * 0.6)
            .clamp(260.0, 560.0)
            .toDouble();

    return AlertDialog(
      title: Text(
        "当前歌单：${widget.playlist.playListName} (${widget.currentIndex + 1}/${_musicList.length})",
        style: styleFontSimkaiBold,
      ),
      content: SizedBox(
        width: double.maxFinite,
        height: dialogHeight,
        child: Column(
          children: [
            TextField(
              controller: searchController,
              style: styleFontSimkai,
              decoration: InputDecoration(
                hintText: "搜索歌名 / 拼音首字母 / 全拼 / 序号ID",
                hintStyle: styleFontSimkai,
                prefixIcon: const Icon(Icons.search),
                suffixIcon: ValueListenableBuilder<String>(
                  valueListenable: queryNotifier,
                  builder: (context, value, _) {
                    if (value.isEmpty) {
                      return const SizedBox.shrink();
                    }
                    return IconButton(
                      tooltip: "清空搜索",
                      icon: const Icon(Icons.clear),
                      onPressed: _clearQuery,
                    );
                  },
                ),
                border: const OutlineInputBorder(),
                isDense: true,
              ),
              onChanged: _onQueryChanged,
            ),
            const SizedBox(height: 6),
            Expanded(child: _buildResultArea(context)),
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.of(context).pop(),
          child: Text("返回", style: styleFontSimkai),
        ),
      ],
    );
  }
}

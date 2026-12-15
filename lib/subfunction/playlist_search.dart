// yakushiin_player
// 播放页「当前歌单」搜索：普通子串 + 拼音首字母 + 拼音全拼 + 歌单排序号匹配
//
// 性能约定：
// - 拼音转换只在构建索引时做一次（可在后台 isolate 中批量计算），输入时不转换拼音；
// - 拼音转换使用单字符拼音表 + 声调字符映射缓存，避免 pinyin 包按短语逐字符子串转换的
//   O(n²) 开销（实测长歌名批量转换从秒级降到毫秒级）；
// - 每个条目把全部可搜索内容归一化后合并为单个 searchBlob，查询时只做一次 contains；
// - 搜索索引 / 拼音 key 会跨弹窗缓存，进入播放页时还会提前预热，避免首次打开卡顿。

import 'dart:async';
import 'dart:isolate';

import 'package:pinyin/pinyin.dart';
import 'package:yakushiin_player/model/gateway_associate/noa_player_v2_music.dart';

/// 拼音匹配工具（参考 game-status-board / atri_webapp 的 AtriPinyin 匹配思路）
///
/// 匹配顺序：原文（小写去空白） → 拼音首字母 → 拼音全拼；
/// 英文/数字/符号保持原样匹配。
class YakushiinPinyin {
  YakushiinPinyin._();

  /// 缓存条目上限，避免长时间运行无限增长
  static const int cacheLimit = 4096;

  static final Map<String, List<String>> _cache = <String, List<String>>{};
  static final RegExp _space = RegExp(r'\s+');

  /// 统一转小写并去掉所有空白
  static String normalize(String text) =>
      text.toLowerCase().replaceAll(_space, '');

  /// 是否包含中文（使用 pinyin 包同一套汉字范围判断，兼容扩展区）
  static bool hasChinese(String text) {
    for (final rune in text.runes) {
      if (ChineseHelper.isChineseCode(rune)) return true;
    }
    return false;
  }

  /// 取一段文本的全部匹配 key（顺序：原文 → 拼音首字母 → 拼音全拼，去重）
  ///
  /// 仅用于单条文本的按需匹配/测试；歌单批量搜索走 [computePlaylistPinyinKeys]。
  static List<String> keysOf(String text) {
    final cached = _cache[text];
    if (cached != null) return cached;
    final keys = <String>[];

    _addKey(keys, normalize(text));
    if (hasChinese(text)) {
      for (final key in computePlaylistPinyinKeys(text)) {
        _addKey(keys, key);
      }
    }
    if (_cache.length >= cacheLimit) _cache.clear();
    _cache[text] = keys;
    return keys;
  }

  static void _addKey(List<String> keys, String key) {
    if (key.isEmpty || keys.contains(key)) return;
    keys.add(key);
  }

  /// query 是否匹配 text（query 忽略大小写与空白）
  static bool matches(String query, String text) {
    final q = normalize(query);
    if (q.isEmpty) return true;
    return _anyMatch(keysOf(text), q);
  }

  static bool _anyMatch(List<String> keys, String q) {
    for (final key in keys) {
      if (key.contains(q)) return true;
    }
    return false;
  }
}

// ---------------------------------------------------------------------------
// 快速拼音 key 转换
// ---------------------------------------------------------------------------

/// 单字符拼音缓存：rune -> 无音调全拼（空字符串表示该汉字不在拼音表中）
final Map<int, String> _charPinyinCache = <int, String>{};
const int _charPinyinCacheLimit = 8192;

/// 带声调元音 -> 无音调 ASCII 字母（与 pinyin 包 convertWithoutTone 相同的映射关系）
final Map<int, int> _toneMarkMap = () {
  final map = <int, int>{};
  final marked = PinyinHelper.allMarkedVowel;
  final unmarked = PinyinHelper.allUnmarkedVowel;
  for (var i = 0; i < marked.length; i++) {
    final mappedIndex = i ~/ 4;
    if (mappedIndex < unmarked.length) {
      map[marked.codeUnitAt(i)] = unmarked.codeUnitAt(mappedIndex);
    }
  }
  // ü -> v（pinyin 包同样把 ü 归一到 v）
  map[0x00FC] = 0x76;
  map[0x00DC] = 0x76;
  return map;
}();

bool _isWhitespaceRune(int rune) {
  if (rune <= 0x20) return true;
  return rune == 0xA0 ||
      rune == 0x1680 ||
      (rune >= 0x2000 && rune <= 0x200A) ||
      rune == 0x2028 ||
      rune == 0x2029 ||
      rune == 0x202F ||
      rune == 0x205F ||
      rune == 0x3000 ||
      rune == 0xFEFF;
}

/// 去掉一个拼音读音的声调，多音字只取拼音表中的第一个读音
String _stripPinyinTone(String raw) {
  final comma = raw.indexOf(',');
  final first = comma >= 0 ? raw.substring(0, comma) : raw;
  final units = first.codeUnits;
  final out = List<int>.filled(units.length, 0);
  var changed = false;
  for (var i = 0; i < units.length; i++) {
    final mapped = _toneMarkMap[units[i]];
    if (mapped != null) {
      out[i] = mapped;
      changed = true;
    } else {
      out[i] = units[i];
    }
  }
  final result = changed ? String.fromCharCodes(out) : first;
  return result.toLowerCase();
}

/// 取单个汉字的无音调拼音（非汉字返回 null；不在拼音表中返回空字符串缓存）
String? _fastPinyinForRune(int rune) {
  if (rune < 0x2E80) {
    return null;
  }
  if (!ChineseHelper.isChineseCode(rune)) {
    return null;
  }
  final cached = _charPinyinCache[rune];
  if (cached != null) {
    return cached.isEmpty ? null : cached;
  }
  final char = String.fromCharCode(rune);
  final raw = PinyinHelper.pinyinMap[char];
  if (raw == null || raw.isEmpty) {
    if (_charPinyinCache.length >= _charPinyinCacheLimit) {
      _charPinyinCache.clear();
    }
    _charPinyinCache[rune] = '';
    return null;
  }
  final pinyin = _stripPinyinTone(raw);
  if (_charPinyinCache.length >= _charPinyinCacheLimit) {
    _charPinyinCache.clear();
  }
  _charPinyinCache[rune] = pinyin;
  return pinyin.isEmpty ? null : pinyin;
}

/// 计算单个歌名的拼音 key（纯函数，仅依赖入参，可在 isolate 中调用）
///
/// 非中文歌名直接返回空列表；中文歌名返回归一化后的拼音首字母/全拼。
/// 非汉字字符（英文/数字/符号/假名等）按原样小写保留，未知汉字跳过（原文搜索仍可命中）。
List<String> computePlaylistPinyinKeys(String name) {
  if (!YakushiinPinyin.hasChinese(name)) {
    return const <String>[];
  }
  final shortBuf = StringBuffer();
  final fullBuf = StringBuffer();
  var hasPinyin = false;
  for (final rune in name.runes) {
    final pinyin = _fastPinyinForRune(rune);
    if (pinyin != null) {
      hasPinyin = true;
      shortBuf.writeCharCode(pinyin.codeUnitAt(0));
      fullBuf.write(pinyin);
      continue;
    }
    if (_isWhitespaceRune(rune) || ChineseHelper.isChineseCode(rune)) {
      continue;
    }
    final char = String.fromCharCode(rune).toLowerCase();
    shortBuf.write(char);
    fullBuf.write(char);
  }
  if (!hasPinyin) {
    return const <String>[];
  }
  final short = shortBuf.toString();
  final full = fullBuf.toString();
  final keys = <String>[];
  if (short.isNotEmpty) {
    keys.add(short);
  }
  if (full.isNotEmpty && full != short) {
    keys.add(full);
  }
  return keys;
}

/// 批量计算歌名拼音 key（顶层函数，供 Isolate.run 调用）
List<List<String>> computePlaylistPinyinKeysBatch(List<String> names) =>
    names.map(computePlaylistPinyinKeys).toList(growable: false);

// ---------------------------------------------------------------------------
// 跨弹窗缓存 & 后台预热
// ---------------------------------------------------------------------------

/// 歌名拼音 key 的跨弹窗缓存：key 为原始歌名，值为归一化后的首字母/全拼 key
final Map<String, List<String>> _playlistPinyinCache = <String, List<String>>{};
const int _playlistPinyinCacheLimit = 4096;

/// 正在后台计算的拼音批次（避免播放页预热和弹窗同时重复启动 isolate）
Future<void>? _pendingPinyinIndexFuture;

/// 读取已缓存的歌名拼音 key（未缓存返回 null）
List<String>? cachedPlaylistPinyinKeys(String name) =>
    _playlistPinyinCache[name];

/// 写入歌名拼音 key 缓存
void cachePlaylistPinyinKeys(Map<String, List<String>> entries) {
  if (_playlistPinyinCache.length + entries.length >
      _playlistPinyinCacheLimit) {
    _playlistPinyinCache.clear();
  }
  _playlistPinyinCache.addAll(entries);
}

Future<void> _computeAndCachePinyinKeys(List<String> names) async {
  List<List<String>> computed;
  try {
    computed = await Isolate.run(() => computePlaylistPinyinKeysBatch(names));
  } catch (_) {
    computed = computePlaylistPinyinKeysBatch(names);
  }
  final cacheEntries = <String, List<String>>{};
  for (var i = 0; i < names.length; i++) {
    cacheEntries[names[i]] = computed[i];
  }
  cachePlaylistPinyinKeys(cacheEntries);
}

/// 确保这些歌名的拼音 key 已缓存（缺失时后台 isolate 计算，可多处安全并发调用）
Future<void> ensurePlaylistPinyinKeys(Iterable<String> names) async {
  final targetNames = <String>{};
  for (final name in names) {
    if (YakushiinPinyin.hasChinese(name)) {
      targetNames.add(name);
    }
  }
  if (targetNames.isEmpty) return;

  while (true) {
    final missing = <String>[];
    for (final name in targetNames) {
      if (_playlistPinyinCache[name] == null) {
        missing.add(name);
      }
    }
    if (missing.isEmpty) return;

    final pending = _pendingPinyinIndexFuture;
    if (pending != null) {
      try {
        await pending;
      } catch (_) {
        // 忽略上一批失败，下面重新计算缺失项
      }
      continue;
    }

    final future = _computeAndCachePinyinKeys(missing);
    _pendingPinyinIndexFuture = future;
    try {
      await future;
    } finally {
      if (identical(_pendingPinyinIndexFuture, future)) {
        _pendingPinyinIndexFuture = null;
      }
    }
    // 本轮已处理完缺失项；若仍然缺失（异常等）则返回，避免死循环
    return;
  }
}

/// 进入播放页后提前预热歌单拼音索引（后台 isolate，不阻塞 UI）
void prewarmPlaylistSearchIndex(List<NoaPlayerV2Music> musicList) {
  if (musicList.isEmpty) return;
  final missingNames = <String>{};
  for (final music in musicList) {
    final name = music.videoName ?? '';
    if (YakushiinPinyin.hasChinese(name) &&
        _playlistPinyinCache[name] == null) {
      missingNames.add(name);
    }
  }
  if (missingNames.isEmpty) return;
  unawaited(ensurePlaylistPinyinKeys(missingNames));
}

// ---------------------------------------------------------------------------
// 搜索索引
// ---------------------------------------------------------------------------

final Map<String, String> _normalizedNameCache = <String, String>{};

String _cachedNormalizedName(String name) {
  final cached = _normalizedNameCache[name];
  if (cached != null) return cached;
  final normalized = YakushiinPinyin.normalize(name);
  if (_normalizedNameCache.length >= _playlistPinyinCacheLimit) {
    _normalizedNameCache.clear();
  }
  _normalizedNameCache[name] = normalized;
  return normalized;
}

void _appendSearchKey(StringBuffer buffer, String key) {
  if (key.isEmpty) return;
  if (buffer.isNotEmpty) buffer.write('\u0000');
  buffer.write(key);
}

/// 歌单条目搜索索引：保留原始列表下标，支持歌名/拼音/歌单排序号
class PlaylistSearchEntry {
  /// 歌曲在原始歌单中的下标（从 0 开始，用于 jump）
  final int originalIndex;

  /// 歌曲名称（原始显示文本）
  final String name;

  /// 歌单内排序号（从 1 开始，列表左侧显示的数字，即用户所说的“ID号”）
  final String serialText;

  /// 预归一化并合并后的可搜索文本（各字段以 \u0000 分隔）
  final String searchBlob;

  const PlaylistSearchEntry({
    required this.originalIndex,
    required this.name,
    required this.serialText,
    required this.searchBlob,
  });

  /// 输入时使用：query 已由 [YakushiinPinyin.normalize] 归一化
  bool matchesNormalized(String normalizedQuery) {
    if (normalizedQuery.isEmpty) return true;
    return searchBlob.contains(normalizedQuery);
  }

  bool matches(String query) =>
      matchesNormalized(YakushiinPinyin.normalize(query));
}

/// 预构建歌单搜索索引（输入时仅做内存 contains，不再做拼音转换）
///
/// [pinyinKeysByName] 传入时按歌名补充拼音首字母/全拼 key；
/// 尚未就绪的歌名先按原文/ID/序号可搜，拼音索引在后台完成后重建。
List<PlaylistSearchEntry> buildPlaylistSearchEntries(
  List<NoaPlayerV2Music> musicList, {
  Map<String, List<String>>? pinyinKeysByName,
}) {
  final entries = <PlaylistSearchEntry>[];
  for (var i = 0; i < musicList.length; i++) {
    final music = musicList[i];
    final name = music.videoName ?? '';
    // 排序号以歌单内展示顺序为准（第 1 首、第 2 首…），不使用数据库 id
    final serialText = '${i + 1}';
    final blob = StringBuffer();
    _appendSearchKey(blob, _cachedNormalizedName(name));
    _appendSearchKey(blob, serialText);
    final pinyinKeys = pinyinKeysByName?[name];
    if (pinyinKeys != null) {
      for (final key in pinyinKeys) {
        _appendSearchKey(blob, key);
      }
    }
    entries.add(
      PlaylistSearchEntry(
        originalIndex: i,
        name: name,
        serialText: serialText,
        searchBlob: blob.toString(),
      ),
    );
  }
  return entries;
}

/// 筛选并返回匹配条目的原始下标列表
List<int> filterPlaylistIndices(
  List<PlaylistSearchEntry> entries,
  String query,
) {
  final q = YakushiinPinyin.normalize(query);
  if (q.isEmpty) {
    return entries.map((entry) => entry.originalIndex).toList();
  }
  return entries
      .where((entry) => entry.matchesNormalized(q))
      .map((entry) => entry.originalIndex)
      .toList();
}

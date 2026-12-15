import 'dart:isolate';

import 'package:flutter_test/flutter_test.dart';
import 'package:yakushiin_player/model/gateway_associate/noa_player_v2_music.dart';
import 'package:yakushiin_player/subfunction/playlist_search.dart';

void main() {
  test('YakushiinPinyin 支持原文/拼音首字母/全拼匹配', () {
    expect(YakushiinPinyin.matches('晴天', '晴天'), isTrue);
    expect(YakushiinPinyin.matches('qt', '晴天'), isTrue);
    expect(YakushiinPinyin.matches('QT', '晴天'), isTrue);
    expect(YakushiinPinyin.matches('qingtian', '晴天'), isTrue);
    expect(YakushiinPinyin.matches('chunai', '纯爱'), isTrue);
    expect(YakushiinPinyin.matches('ca', '纯爱'), isTrue);
    expect(YakushiinPinyin.matches('makeawish', 'Make a wish come true'), isTrue);
    expect(YakushiinPinyin.matches('xx', '晴天'), isFalse);
  });

  test('歌单条目支持歌名/拼音首字母/歌单排序号筛选（不使用数据库 id）', () {
    final list = [
      NoaPlayerV2Music(id: 101, videoName: '晴天', videoUrl: ''),
      NoaPlayerV2Music(
        id: 202,
        videoName: 'Make a wish come true',
        videoUrl: '',
      ),
      NoaPlayerV2Music(id: 303, videoName: '纯爱', videoUrl: ''),
    ];
    final pinyinKeysByName = <String, List<String>>{
      for (final music in list)
        music.videoName!: computePlaylistPinyinKeys(music.videoName!),
    };
    final entries = buildPlaylistSearchEntries(
      list,
      pinyinKeysByName: pinyinKeysByName,
    );
    expect(filterPlaylistIndices(entries, ''), [0, 1, 2]);
    expect(filterPlaylistIndices(entries, '晴天'), [0]);
    expect(filterPlaylistIndices(entries, 'qt'), [0]);
    expect(filterPlaylistIndices(entries, 'chunai'), [2]);
    expect(filterPlaylistIndices(entries, 'make'), [1]);
    // 排序号：第 2 首 / 第 3 首
    expect(filterPlaylistIndices(entries, '2'), [1]);
    expect(filterPlaylistIndices(entries, '3'), [2]);
    // 数据库 id 不参与搜索
    expect(filterPlaylistIndices(entries, '202'), isEmpty);
    expect(filterPlaylistIndices(entries, '303'), isEmpty);
    expect(filterPlaylistIndices(entries, 'not-exists'), isEmpty);
  });

  test('拼音 key 可在 isolate 中批量计算并缓存', () async {
    final names = ['晴天', '纯爱', 'Make a wish come true'];
    final result = await Isolate.run(
      () => computePlaylistPinyinKeysBatch(names),
    );
    expect(result[0], contains('qt'));
    expect(result[1], contains('chunai'));
    expect(result[2], isEmpty);
    cachePlaylistPinyinKeys({
      for (var i = 0; i < names.length; i++) names[i]: result[i],
    });
    expect(cachedPlaylistPinyinKeys('晴天'), result[0]);
  });
}

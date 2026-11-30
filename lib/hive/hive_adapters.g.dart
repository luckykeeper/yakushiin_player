// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'hive_adapters.dart';

// **************************************************************************
// AdaptersGenerator
// **************************************************************************

class GatewaySettingAdapter extends TypeAdapter<GatewaySetting> {
  @override
  final typeId = 0;

  @override
  GatewaySetting read(BinaryReader reader) {
    final numOfFields = reader.readByte();
    final fields = <int, dynamic>{
      for (int i = 0; i < numOfFields; i++) reader.readByte(): reader.read(),
    };
    return GatewaySetting(
      id: fields[0] == null ? 0 : (fields[0] as num).toInt(),
      gatewayAddress: fields[1] as String,
      gatewayToken: fields[2] as String,
      weatherApiToken: fields[3] as String,
      tvMode: fields[4] == null ? false : fields[4] as bool,
      anime4kMode: fields[5] == null ? "off" : fields[5] as String,
      audioChannel: fields[6] == null ? "music" : fields[6] as String,
      deepLinkEnabled: fields[7] == null ? false : fields[7] as bool,
      p2pEnabled: fields[8] == null ? false : fields[8] as bool,
      p2pDeviceId: fields[9] == null ? '' : fields[9] as String,
    );
  }

  @override
  void write(BinaryWriter writer, GatewaySetting obj) {
    writer
      ..writeByte(10)
      ..writeByte(0)
      ..write(obj.id)
      ..writeByte(1)
      ..write(obj.gatewayAddress)
      ..writeByte(2)
      ..write(obj.gatewayToken)
      ..writeByte(3)
      ..write(obj.weatherApiToken)
      ..writeByte(4)
      ..write(obj.tvMode)
      ..writeByte(5)
      ..write(obj.anime4kMode)
      ..writeByte(6)
      ..write(obj.audioChannel)
      ..writeByte(7)
      ..write(obj.deepLinkEnabled)
      ..writeByte(8)
      ..write(obj.p2pEnabled)
      ..writeByte(9)
      ..write(obj.p2pDeviceId);
  }

  @override
  int get hashCode => typeId.hashCode;

  @override
  bool operator ==(Object other) =>
      identical(this, other) ||
      other is GatewaySettingAdapter &&
          runtimeType == other.runtimeType &&
          typeId == other.typeId;
}

class NoaPlayerV2PlayListAdapter extends TypeAdapter<NoaPlayerV2PlayList> {
  @override
  final typeId = 1;

  @override
  NoaPlayerV2PlayList read(BinaryReader reader) {
    final numOfFields = reader.readByte();
    final fields = <int, dynamic>{
      for (int i = 0; i < numOfFields; i++) reader.readByte(): reader.read(),
    };
    return NoaPlayerV2PlayList(
      id: (fields[0] as num?)?.toInt(),
      playListName: fields[1] as String?,
      musicList: (fields[2] as List?)?.cast<NoaPlayerV2Music>(),
    );
  }

  @override
  void write(BinaryWriter writer, NoaPlayerV2PlayList obj) {
    writer
      ..writeByte(3)
      ..writeByte(0)
      ..write(obj.id)
      ..writeByte(1)
      ..write(obj.playListName)
      ..writeByte(2)
      ..write(obj.musicList);
  }

  @override
  int get hashCode => typeId.hashCode;

  @override
  bool operator ==(Object other) =>
      identical(this, other) ||
      other is NoaPlayerV2PlayListAdapter &&
          runtimeType == other.runtimeType &&
          typeId == other.typeId;
}

class NoaPlayerV2MusicAdapter extends TypeAdapter<NoaPlayerV2Music> {
  @override
  final typeId = 2;

  @override
  NoaPlayerV2Music read(BinaryReader reader) {
    final numOfFields = reader.readByte();
    final fields = <int, dynamic>{
      for (int i = 0; i < numOfFields; i++) reader.readByte(): reader.read(),
    };
    return NoaPlayerV2Music(
      id: (fields[0] as num?)?.toInt(),
      playListID: (fields[1] as num?)?.toInt(),
      videoName: fields[2] as String?,
      videoUrl: fields[3] as String?,
      videoShareUrl: fields[4] as String?,
      videoMd5: fields[5] as String?,
      subTitleName: fields[6] as String?,
      subTitleUrl: fields[7] as String?,
      subTitleLang: fields[8] as String?,
      subTitleMd5: fields[9] as String?,
      volumeRatio: fields[11] == null ? 100 : (fields[11] as num).toDouble(),
    )..nowPlaying = fields[10] as bool;
  }

  @override
  void write(BinaryWriter writer, NoaPlayerV2Music obj) {
    writer
      ..writeByte(12)
      ..writeByte(0)
      ..write(obj.id)
      ..writeByte(1)
      ..write(obj.playListID)
      ..writeByte(2)
      ..write(obj.videoName)
      ..writeByte(3)
      ..write(obj.videoUrl)
      ..writeByte(4)
      ..write(obj.videoShareUrl)
      ..writeByte(5)
      ..write(obj.videoMd5)
      ..writeByte(6)
      ..write(obj.subTitleName)
      ..writeByte(7)
      ..write(obj.subTitleUrl)
      ..writeByte(8)
      ..write(obj.subTitleLang)
      ..writeByte(9)
      ..write(obj.subTitleMd5)
      ..writeByte(10)
      ..write(obj.nowPlaying)
      ..writeByte(11)
      ..write(obj.volumeRatio);
  }

  @override
  int get hashCode => typeId.hashCode;

  @override
  bool operator ==(Object other) =>
      identical(this, other) ||
      other is NoaPlayerV2MusicAdapter &&
          runtimeType == other.runtimeType &&
          typeId == other.typeId;
}

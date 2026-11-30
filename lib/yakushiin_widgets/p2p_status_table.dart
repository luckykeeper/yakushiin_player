import 'package:flutter/material.dart';
import 'package:yakushiin_player/services/noa_p2p_bridge.dart';
import 'package:yakushiin_player/theme/font.dart';

class P2PStatusTable extends StatelessWidget {
  final P2PStatus status;

  const P2PStatusTable({super.key, required this.status});

  @override
  Widget build(BuildContext context) {
    final rows = <TableRow>[];
    if (status.peers.isEmpty) {
      rows.add(
        TableRow(
          children: [
            Text("（暂无其他设备）", style: styleFontSimkai),
            const SizedBox.shrink(),
            const SizedBox.shrink(),
          ],
        ),
      );
    }
    for (final peer in status.peers) {
      rows.add(
        TableRow(
          children: [
            Text(status.displayPeerName(peer), style: styleFontSimkai),
            Text(_peerType(peer), style: styleFontSimkai),
            Text(_linkStats(peer), style: styleFontSimkai),
          ],
        ),
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text("设备连接状态", style: styleFontSimkaiCyanBold),
        const SizedBox(height: 4),
        Table(
          columnWidths: const {
            0: FlexColumnWidth(2),
            1: FlexColumnWidth(2),
            2: FlexColumnWidth(3),
          },
          border: TableBorder.all(color: Colors.cyan[300] ?? Colors.cyan),
          children: [
            TableRow(
              children: [
                Text("对端设备", style: styleFontSimkaiBold),
                Text("连接方式", style: styleFontSimkaiBold),
                Text("收发 / 最后活跃", style: styleFontSimkaiBold),
              ],
            ),
            ...rows,
          ],
        ),
        const SizedBox(height: 4),
        Text(_holePunchText(), style: styleFontSimkai),
        ...status.holePunchEvents.reversed
            .take(5)
            .map((event) => Text(_eventText(event), style: styleFontSimkai)),
      ],
    );
  }

  String _linkStats(String peer) {
    final link = status.links[peer];
    if (link == null) return "-";
    final active = link.lastActive.isEmpty ? '-' : link.lastActive;
    return "↑${_humanBytes(link.bytesSent)} ↓${_humanBytes(link.bytesRecv)} · $active";
  }

  static String _humanBytes(int bytes) {
    if (bytes < 0) return '-';
    const units = ['B', 'K', 'M', 'G', 'T'];
    double value = bytes.toDouble();
    int unit = 0;
    while (value >= 1024 && unit < units.length - 1) {
      value /= 1024;
      unit++;
    }
    if (unit == 0) return '${bytes}B';
    // 小于 10 保留 2 位，小于 100 保留 1 位，否则取整，避免数字过长。
    final digits = value < 10 ? 2 : (value < 100 ? 1 : 0);
    return '${value.toStringAsFixed(digits)}${units[unit]}';
  }

  String _holePunchText() {
    final hp = status.lastHolePunch;
    if (hp.strategy.isEmpty && hp.protocol.isEmpty) return "最近打洞：无";
    return "最近打洞：${hp.protocol} ${hp.strategy} · ${hp.success ? '成功' : '失败'} · ${hp.localMapped} → ${hp.remote} ${hp.detail}";
  }

  String _eventText(P2PHolePunchInfo event) {
    return "  tid=${event.tid} ${event.protocol}/${event.strategy} ${event.success ? '成功' : '失败'} · ${event.localMapped} → ${event.remote} · ${event.detail}";
  }

  String _peerType(String peer) {
    final value = status.peerTypes[peer] ?? '';
    if (value.isEmpty) return "仅信令";
    return switch (value) {
      'tcp_lan' => '局域网TCP直连',
      'quic_lan' => '局域网QUIC直连',
      'tcp_wan' => '广域网TCP直连',
      'quic_wan' => '广域网QUIC直连',
      '打洞udp' => 'UDP打洞',
      'wss_relay' => 'WSS中继',
      'http_fallback' => '网关下载',
      _ => value,
    };
  }
}

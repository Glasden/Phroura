import 'dart:io';
import 'dart:ui' as ui;

import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/pages/chat/attach.dart';
import 'package:phroura/pages/chat/conversation.dart';
import 'package:phroura/pages/chat/picture_flight.dart';
import 'package:phroura/pages/chat/viewer.dart';
import 'package:phroura/state/attachments.dart';
import 'package:phroura/state/fake/fake_attachments.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/models.dart';
import 'package:phroura/state/sessions.dart';
import 'package:phroura/state/prompt.dart';
import 'package:phroura/state/store.dart';
import 'package:phroura/theme/palette.g.dart';

import 'chat_support.dart';
import 'support/shots.dart';

// The input's attachments (DESIGN-mobile §5.4, ADR-0055): the "+" menu, the
// cards, sending them, and the pictures in a user's bubble (§5.2).

/// Pictures on disk for the cards' thumbnails, made with the engine.
Future<List<String>> _pictures(WidgetTester tester, int n) async {
  final out = <String>[];
  await tester.runAsync(() async {
    final dir = await Directory.systemTemp.createTemp('phroura-attach');
    for (var i = 0; i < n; i++) {
      const w = 300.0, h = 400.0;
      final p = Palette.light;
      final rec = ui.PictureRecorder();
      final c = ui.Canvas(rec);
      c.drawRect(const ui.Rect.fromLTWH(0, 0, w, h), ui.Paint()..color = i.isEven ? p.overlay : p.raised);
      c.drawRect(ui.Rect.fromLTWH(30, 40.0 + i * 30, 240, 60), ui.Paint()..color = i.isEven ? p.success : p.info);
      c.drawCircle(const ui.Offset(150, 300), 50, ui.Paint()..color = p.border);
      final image = await rec.endRecording().toImage(w.toInt(), h.toInt());
      final data = await image.toByteData(format: ui.ImageByteFormat.png);
      image.dispose();
      final f = File('${dir.path}/shot-$i.png');
      await f.writeAsBytes(data!.buffer.asUint8List());
      out.add(f.path);
    }
  });
  return out;
}

/// Decodes the cards' thumbnails in the real zone before the page asks for
/// them: a load the page starts in the test's fake zone never finishes.
Future<void> _precache(WidgetTester tester, List<String> paths) async {
  final context = tester.element(find.byType(AttachMenu));
  await tester.runAsync(() async {
    for (final p in paths) {
      await precacheImage(ResizeImage(FileImage(File(p)), width: (AttachSize.card * dpr).round()), context);
    }
  });
}

/// Fetches the pictures of [id]'s user messages in the real zone, as
/// fetchImages does for what the agent read.
Future<void> _fetchSent(WidgetTester tester, PhoneStore store, String id) async {
  final h = store.chats.open(id);
  await tester.runAsync(() async {
    for (final r in h.state.rows) {
      if (r.kind != 'user') continue;
      for (var k = 0; k < r.images; k++) {
        await h.image(offset: r.offset, toolId: null, index: k);
      }
    }
  });
  h.close();
}

/// A decode an earlier test started in its fake zone stays in the shared
/// image cache, unfinished, under the same bytes: start from an empty one.
void _freshImageCache() {
  PaintingBinding.instance.imageCache
    ..clear()
    ..clearLiveImages();
}

/// Opens the page on the session with pictures. Its pictures are fetched in
/// the real zone first: the fakes keep one future per picture for the whole
/// file, and one first asked for by a page, in a test's fake zone, would
/// never finish for the tests after it.
Future<void> _open(WidgetTester tester, PhoneStore store) async {
  await _fetchSent(tester, store, 'attach');
  await pumpChat(tester, store, 'attach');
}

LocalFile _file(String path, String name, int size) => LocalFile(path: path, name: name, size: size);

Finder _row(String label) => find.bySemanticsLabel(label);

/// The chat sessions, with 'attach' run by [agent].
List<SessionView> _withAgent(AgentKind agent) => [
  for (final s in chatSessions(fixedNow))
    if (s.id != 'attach')
      s
    else
      SessionView(
        id: s.id,
        name: s.name,
        title: s.title,
        project: s.project,
        path: s.path,
        created: s.created,
        agent: agent,
        state: s.state,
      ),
];

void main() {
  testWidgets('the + opens the menu in place; a row picks, then the cards upload', (tester) async {
    final pics = await _pictures(tester, 2);
    final picker = FakePicker({
      AttachSource.photos: [_file(pics[0], 'IMG_1.jpg', 480000), _file(pics[1], 'IMG_2.jpg', 520000)],
    });
    final store = chatStore(picker: picker);
    await _open(tester, store);
    await tester.tap(find.bySemanticsLabel('添加附件'));
    await settle(tester);
    expect(_row('拍照'), findsOneWidget);
    expect(_row('照片'), findsOneWidget);
    expect(_row('文件'), findsOneWidget);

    await tester.tap(_row('照片'));
    await settle(tester);
    expect(picker.asked, [(AttachSource.photos, Attachments.max)]);
    expect(_row('拍照'), findsNothing, reason: 'the menu closed');
    final chat = chatOf(store, 'attach');
    expect(chat.attachments.value.map((a) => a.file.name), ['IMG_1.jpg', 'IMG_2.jpg']);
    expect(find.byType(AttachmentCard), findsNWidgets(2));
  });

  testWidgets('tapping beside the open menu, or back, closes it', (tester) async {
    await _open(tester, chatStore());
    await tester.tap(find.bySemanticsLabel('添加附件'));
    await settle(tester);
    await tester.tapAt(const Offset(200, 300));
    await settle(tester);
    expect(_row('拍照'), findsNothing);

    await tester.tap(find.bySemanticsLabel('添加附件'));
    await settle(tester);
    await tester.binding.handlePopRoute();
    await settle(tester);
    expect(_row('拍照'), findsNothing);
    expect(find.byType(AttachmentStrip), findsNothing);
  });

  testWidgets('the open menu leaves the conversation where it was', (tester) async {
    // A conversation longer than the screen, kept at its end.
    await pumpChat(tester, chatStore(), r'$3');
    expect(find.text('另 1 个在等你'), findsOneWidget, reason: 'a row of capsules over the input');
    final before = tester.getTopLeft(find.byType(UserBubble).last);
    await tester.tap(find.bySemanticsLabel('添加附件'));
    await settle(tester);
    expect(find.text('另 1 个在等你'), findsNothing, reason: 'the row steps aside');
    expect(tester.getTopLeft(find.byType(UserBubble).last), before);
  });

  testWidgets('the menu carries the + while it is small, then is gone', (tester) async {
    await _open(tester, chatStore());
    final plus = find.descendant(of: find.byType(AttachMenu), matching: find.byType(AttachPlus));
    await tester.tap(find.bySemanticsLabel('添加附件'));
    await settle(tester);
    expect(plus, findsNothing, reason: 'open, the pane has its rows');
    await tester.tapAt(const Offset(200, 300));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 170));
    expect(plus, findsOneWidget, reason: 'shrinking into the +');
    await settle(tester);
    expect(plus, findsNothing);
    expect(find.byType(AttachPlus), findsOneWidget, reason: "the input's own");
  });

  testWidgets('a pick that comes to nothing says so above the input', (tester) async {
    await _open(tester, chatStore());
    await tester.tap(find.bySemanticsLabel('添加附件'));
    await settle(tester);
    await tester.tap(_row('拍照'));
    await settle(tester);
    expect(find.text('没能加进来'), findsOneWidget);
    await tester.pump(const Duration(seconds: 5));
    await settle(tester);
    expect(find.text('没能加进来'), findsNothing);
  });

  testWidgets('send waits for every upload, then carries the paths and clears', (tester) async {
    final pics = await _pictures(tester, 1);
    final store = chatStore();
    await _open(tester, store);
    final chat = chatOf(store, 'attach');
    chat.attachments.add([_file(pics[0], 'IMG_1.jpg', 480000), _file('/nowhere/report.pdf', 'report.pdf', 2400000)]);
    await tester.enterText(find.byType(TextField), '看看这两个');
    await settle(tester);
    expect(find.text('看看这两个'), findsOneWidget, reason: 'typed');

    await tester.tap(find.bySemanticsLabel('发送'));
    await settle(tester);
    expect(chat.sent, isEmpty, reason: 'still uploading');
    expect(find.text('看看这两个'), findsOneWidget, reason: 'kept after a send that could not go');

    chat.attachments.finish('a0');
    chat.attachments.finish('a1');
    await settle(tester);
    expect(find.text('看看这两个'), findsOneWidget, reason: 'kept after the uploads');
    await tester.tap(find.bySemanticsLabel('发送'));
    await settle(tester);
    expect(chat.sent, ['看看这两个']);
    expect(chat.sentAttachments.single, [
      '/home/u/.phroura/uploads/20261114/IMG_1.jpg',
      '/home/u/.phroura/uploads/20261114/report.pdf',
    ]);
    expect(chat.attachments.value, isEmpty);
    expect(find.byType(AttachmentStrip), findsNothing);
    expect(tester.widget<TextField>(find.byType(TextField)).controller!.text, isEmpty);
  });

  testWidgets('attachments alone can be sent; a send that did not go keeps them', (tester) async {
    final store = chatStore();
    await _open(tester, store);
    final chat = chatOf(store, 'attach');
    chat.attachments.add([_file('/nowhere/a.txt', 'a.txt', 12)]);
    chat.attachments.finish('a0');
    chat.nextSent = const Sent.not(NotSent.running);
    await settle(tester);
    await tester.tap(find.bySemanticsLabel('发送'));
    await settle(tester);
    expect(chat.sent, ['']);
    expect(chat.attachments.value, hasLength(1));
  });

  testWidgets('only an agent that takes files has the +', (tester) async {
    await _open(tester, chatStore(sessions: _withAgent(AgentKind.pi)));
    expect(find.bySemanticsLabel('添加附件'), findsNothing);
    expect(find.byType(AttachPlus), findsNothing);
    await shot(tester, 'chat-no-attachments');
  });

  testWidgets('agy needs words with the files (ADR-0063)', (tester) async {
    final store = chatStore(sessions: _withAgent(AgentKind.agy));
    await _open(tester, store);
    expect(find.bySemanticsLabel('添加附件'), findsOneWidget);
    final chat = chatOf(store, 'attach');
    chat.attachments.add([_file('/nowhere/a.txt', 'a.txt', 12)]);
    chat.attachments.finish('a0');
    await settle(tester);
    expect(find.text('附件要配一句话才能发给 Antigravity'), findsOneWidget);
    await shot(tester, 'chat-agy-attach-need-text');
    await tester.tap(find.bySemanticsLabel('发送'));
    await settle(tester);
    expect(chat.sent, isEmpty, reason: 'files alone do not go');
    await tester.enterText(find.byType(TextField), '看看这个');
    await settle(tester);
    await tester.tap(find.bySemanticsLabel('发送'));
    await settle(tester);
    expect(chat.sent, ['看看这个']);
    expect(chat.sentAttachments.single, ['/home/u/.phroura/uploads/20261114/a.txt']);
  });

  testWidgets('remove takes a card out; a failed one retries when tapped', (tester) async {
    final store = chatStore();
    await _open(tester, store);
    final chat = chatOf(store, 'attach');
    chat.attachments.add([_file('/nowhere/a.txt', 'a.txt', 12), _file('/nowhere/b.txt', 'b.txt', 12)]);
    chat.attachments.fail('a1');
    await settle(tester);
    await tester.tap(find.bySemanticsLabel('移除 a.txt'));
    await settle(tester);
    expect(chat.attachments.removed, ['a0']);
    await tester.tap(find.bySemanticsLabel(RegExp('^b.txt')));
    await settle(tester);
    expect(chat.attachments.retried, ['a1']);
  });

  testWidgets('a full message dims the rows and says why', (tester) async {
    final picker = FakePicker({AttachSource.files: []});
    final store = chatStore(picker: picker);
    await _open(tester, store);
    final chat = chatOf(store, 'attach');
    chat.attachments.add([for (var i = 0; i < 20; i++) _file('/nowhere/f$i.txt', 'f$i.txt', 10)]);
    await settle(tester);
    await tester.tap(find.bySemanticsLabel('添加附件'));
    await settle(tester);
    expect(find.text('一条消息最多 20 个附件'), findsOneWidget);
    await tester.tap(_row('文件'));
    await settle(tester);
    expect(picker.asked, isEmpty);
  });

  testWidgets('a user message shows its pictures in one row, the rest folded', (tester) async {
    _freshImageCache();
    final store = chatStore();
    await _open(tester, store);
    await decodeImages(tester);
    expect(find.bySemanticsLabel('你发送的图片'), findsNWidgets(5));
    expect(find.text('+3'), findsOneWidget);
    final shown = tester.widget<Image>(
      find.descendant(of: find.byType(UserBubble), matching: find.byType(Image)).first,
    );
    expect(shown.image, isA<ResizeImage>(), reason: 'decoded for its cell, not whole');
  });

  testWidgets('from "+n" the picture under it grows out; one folded fades, the cells all back', (tester) async {
    _freshImageCache();
    final store = chatStore();
    await _open(tester, store);
    await decodeImages(tester);
    final cells = find.byType(PictureSpotBox, skipOffstage: false);
    expect(cells, findsNWidgets(5));
    await tester.tap(find.text('+3'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 16));
    // Its "+3" goes along over the picture as it leaves the cell.
    expect(find.text('+3', skipOffstage: false), findsNWidgets(2));
    await tester.pump(const Duration(milliseconds: 150));
    expect(find.text('+3', skipOffstage: false), findsOneWidget, reason: 'gone from the picture in flight');
    await settle(tester);
    expect(find.text('3 / 5'), findsOneWidget);

    await tester.fling(find.byType(PageView), const Offset(-300, 0), 1000);
    await settle(tester);
    expect(find.text('4 / 5'), findsOneWidget);
    await tester.tap(find.bySemanticsLabel('关闭'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 16));
    await tester.pump(const Duration(milliseconds: 100));
    // No cell of its own: it fades where it is, a little smaller.
    final layer = find.descendant(of: find.byKey(PictureRoute.clipKey), matching: find.byType(Opacity)).first;
    expect(tester.widget<Opacity>(layer).opacity, lessThan(1));
    for (var i = 0; i < 5; i++) {
      expect(
        tester.widget<Opacity>(find.descendant(of: cells.at(i), matching: find.byType(Opacity)).first).opacity,
        1,
        reason: 'cell $i is there under it',
      );
    }
    await settle(tester);
    expect(find.byType(ImageViewer), findsNothing);
  });

  testWidgets('an attached picture grows out of its card and goes back into it', (tester) async {
    final pics = await _pictures(tester, 2);
    final store = chatStore();
    await _open(tester, store);
    await _precache(tester, pics);
    chatOf(store, 'attach').attachments.set([
      Attachment(id: 'a', file: _file(pics[0], 'IMG_1.jpg', 480000), phase: AttachPhase.done, uploaded: 480000),
      Attachment(id: 'b', file: _file(pics[1], 'IMG_2.jpg', 520000), phase: AttachPhase.done, uploaded: 520000),
    ]);
    await tester.enterText(find.byType(TextField), '登录页的两张截图');
    await settle(tester);
    final card = find.descendant(of: find.byType(AttachmentCard).first, matching: find.byType(PictureSpotBox));
    final rect = tester.getRect(card);
    // Away from the remove button over its top right.
    await tester.tapAt(rect.bottomLeft + const Offset(12, -12));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 16));
    final clip = tester.widget<ClipRRect>(find.byKey(PictureRoute.clipKey)).clipper!.getClip(Size.zero).outerRect;
    expect(clip.center.dx, closeTo(rect.center.dx, 12));
    expect(clip.center.dy, closeTo(rect.center.dy, 12));
    await settle(tester);
    expect(find.text('IMG_1.jpg'), findsOneWidget);
    final picture = tester.getRect(find.descendant(of: find.byType(ImageViewer), matching: find.byType(Image)).first);
    expect(picture.width / picture.height, closeTo(300 / 400, .01), reason: 'its own shape, from the card at once');

    await tester.tap(find.bySemanticsLabel('关闭'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 270));
    final back = tester.widget<ClipRRect>(find.byKey(PictureRoute.clipKey)).clipper!.getClip(Size.zero).outerRect;
    expect(back.center.dx, closeTo(rect.center.dx, 2));
    expect(back.center.dy, closeTo(rect.center.dy, 2));
    expect(back.width, closeTo(rect.width, 2));
    await settle(tester);
    expect(find.byType(ImageViewer), findsNothing);
  });

  test('file sizes read short', () {
    expect(fileSize(512), '512 B');
    expect(fileSize(34 * 1024), '34 KB');
    expect(fileSize((1.2 * 1024 * 1024).round()), '1.2 MB');
    expect(fileSize(15 * 1024 * 1024), '15 MB');
  });

  for (final (look, theme, material) in looks) {
    testWidgets('attach menu $look', (tester) async {
      await _open(tester, chatStore(theme: theme, material: material));
      await tester.tap(find.bySemanticsLabel('添加附件'));
      await settle(tester);
      await shot(tester, 'chat-attach-menu-$look');
    });

    testWidgets('attach cards $look', (tester) async {
      final pics = await _pictures(tester, 3);
      final store = chatStore(theme: theme, material: material);
      await _open(tester, store);
      await _precache(tester, pics);
      final chat = chatOf(store, 'attach');
      final files = [
        _file(pics[0], 'IMG_1.jpg', 480000),
        _file(pics[1], 'IMG_2.jpg', 520000),
        _file(pics[2], 'IMG_3.jpg', 510000),
        _file('/nowhere/orders-export.csv', 'orders-export.csv', 2400000),
        _file('/nowhere/design-review-notes.pdf', 'design-review-notes.pdf', 880000),
      ];
      chat.attachments.set([
        Attachment(id: 'a', file: files[0], phase: AttachPhase.done, uploaded: 480000, remote: '/r/a'),
        Attachment(id: 'b', file: files[1], uploaded: 200000),
        Attachment(id: 'c', file: files[2], phase: AttachPhase.failed),
        Attachment(id: 'd', file: files[3], uploaded: 1100000),
        Attachment(id: 'e', file: files[4], phase: AttachPhase.failed),
      ]);
      await tester.enterText(find.byType(TextField), '登录页的三张截图和导出的数据');
      await settle(tester);
      await shot(tester, 'chat-attach-cards-$look');
    });

    testWidgets('attach sent $look', (tester) async {
      _freshImageCache();
      final store = chatStore(theme: theme, material: material);
      await _open(tester, store);
      await decodeImages(tester);
      await shot(tester, 'chat-attach-sent-$look');
    });
  }
}

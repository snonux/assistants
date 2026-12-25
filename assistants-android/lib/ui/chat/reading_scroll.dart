/// Scrolling for a chat that grows at its bottom while it is read.
///
/// The transcript is a reversed list: offset 0 is the newest text, so a
/// list resting there follows a growing answer by itself. Away from the
/// bottom the same arithmetic works against the reader: every chunk makes
/// the content below taller, and what they read moves up. The position
/// here undoes that during layout, by exactly the amount the message at
/// the top of the screen moved, so nothing is painted in between and a
/// drag or fling in progress keeps its activity (no `jumpTo`).
library;

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/rendering.dart';

/// Within this distance of the bottom the list counts as following the
/// answer; beyond it the reader's place is held.
const followThreshold = 24.0;

/// Corrections below this are rounding noise of the layout.
const _noise = 0.01;

class ReadingScrollController extends ScrollController {
  ReadingScrollController({required this.itemCount});

  /// Goes on the transcript's `SliverList`: its laid out children say
  /// where each message is.
  final sliver = GlobalKey();

  /// How many items the list has now. The list is built newest first, so
  /// an item's index changes with every new message; counted from the
  /// oldest it does not.
  final int Function() itemCount;

  /// The reader has left the bottom: the list holds their place.
  bool get away => hasClients && position.pixels > followThreshold;

  /// Back to the newest text, which resumes following.
  void toNewest({bool animate = true}) {
    if (!hasClients) return;
    if (!animate) {
      jumpTo(0);
      return _settle();
    }
    unawaited(animateTo(0, duration: const Duration(milliseconds: 250), curve: Curves.easeOut).then((_) {
      // Not when a finger stopped it on the way.
      if (hasClients && position.pixels <= 0) _settle();
    }));
  }

  /// The next layout ends at the bottom ([_ReadingPosition._settling]).
  void _settle() {
    final at = position;
    if (at is! _ReadingPosition) return;
    at._settling = true;
    // For that one layout: the reader may scroll away right after it.
    WidgetsBinding.instance
      ..addPostFrameCallback((_) => at._settling = false)
      ..ensureVisualUpdate();
  }

  @override
  ScrollPosition createScrollPosition(ScrollPhysics physics, ScrollContext context, ScrollPosition? oldPosition) =>
      _ReadingPosition(this, physics: physics, context: context, oldPosition: oldPosition, debugLabel: debugLabel);
}

/// Where the message at the top of the screen was at the last layout.
class _Anchor {
  const _Anchor(this.fromOldest, this.top, this.viewport);

  /// The item, counted from the oldest.
  final int fromOldest;

  /// Its upper edge as a scroll offset (distance from the list's bottom).
  /// Text is added at the lower end of a message, so the upper edge is
  /// what has to stay.
  final double top;

  /// The list's height then: the status line and the keyboard take from
  /// its lower end, which moves the content just as a longer answer does.
  final double viewport;
}

class _ReadingPosition extends ScrollPositionWithSingleContext {
  _ReadingPosition(this.owner, {required super.physics, required super.context, super.oldPosition, super.debugLabel});

  final ReadingScrollController owner;
  _Anchor? _anchor;

  /// What the list itself corrected since the last layout (it does when
  /// a message that changed size off screen comes back): the anchor
  /// moved by that much without the reader's text moving.
  double _fromList = 0;
  bool _correcting = false;

  /// The list was just sent to the bottom and has to end there. The lazy
  /// list places the messages that lead down to it from the offset of
  /// the last one it kept; that offset is of before, and a new message
  /// at the bottom moves each message to its neighbour's place. Where the
  /// heights differ the list corrects the position by the difference,
  /// which left it that far above the bottom, and no longer following.
  bool _settling = false;

  @override
  void correctBy(double correction) {
    if (!_correcting) _fromList += correction;
    super.correctBy(correction);
  }

  /// Called at the end of every layout of the list. Returning false asks
  /// for another layout at the corrected offset, within the same frame.
  @override
  bool applyContentDimensions(double minScrollExtent, double maxScrollExtent) {
    final list = _list;
    final shift = list == null ? 0.0 : _shift(list);
    _fromList = 0;
    if (_settling ? pixels > 0 : pixels > followThreshold) {
      final to = _settling ? 0.0 : (pixels + shift).clamp(minScrollExtent, maxScrollExtent);
      if ((to - pixels).abs() > _noise) {
        _correcting = true;
        correctBy(to - pixels);
        _correcting = false;
        return false;
      }
    }
    _anchor = list == null ? null : _pick(list);
    return super.applyContentDimensions(minScrollExtent, maxScrollExtent);
  }

  RenderSliverMultiBoxAdaptor? get _list {
    final object = owner.sliver.currentContext?.findRenderObject();
    if (object is! RenderSliverMultiBoxAdaptor || !object.attached || object.geometry == null) return null;
    return object;
  }

  double _top(RenderSliverMultiBoxAdaptor list, RenderBox child) =>
      (list.childScrollOffset(child) ?? 0) + _height(child);

  /// The height of a list item, from the [Measured] inside it.
  double _height(RenderObject item) {
    RenderObject? at = item;
    while (at != null && at is! _RenderMeasured) {
      RenderObject? inner;
      at.visitChildren((child) => inner ??= child);
      at = inner;
    }
    return at is _RenderMeasured ? at.height : 0;
  }

  /// How far the anchor moved on the screen since the last layout for
  /// other reasons than scrolling; the anchor is brought up to date.
  double _shift(RenderSliverMultiBoxAdaptor list) {
    final was = _anchor;
    if (was == null) return 0;
    final index = owner.itemCount() - 1 - was.fromOldest;
    for (var child = list.firstChild; child != null; child = list.childAfter(child)) {
      if (list.indexOf(child) != index) continue;
      final top = _top(list, child);
      final viewport = list.constraints.viewportMainAxisExtent;
      _anchor = _Anchor(was.fromOldest, top, viewport);
      return (top - was.top) - (viewport - was.viewport) - _fromList;
    }
    return 0;
  }

  /// The topmost message on the screen: everything that can grow is at
  /// or below it.
  _Anchor? _pick(RenderSliverMultiBoxAdaptor list) {
    final end = list.constraints.scrollOffset + list.constraints.remainingPaintExtent;
    RenderBox? found;
    for (var child = list.firstChild; child != null; child = list.childAfter(child)) {
      if ((list.childScrollOffset(child) ?? 0) >= end) break;
      found = child;
    }
    if (found == null) return null;
    final fromOldest = owner.itemCount() - 1 - list.indexOf(found);
    return _Anchor(fromOldest, _top(list, found), list.constraints.viewportMainAxisExtent);
  }
}

/// Wraps every item of the transcript and remembers its height. The
/// scroll position needs it in the middle of the list's layout, where
/// Flutter lets only a box's parent read its size.
class Measured extends SingleChildRenderObjectWidget {
  const Measured({super.key, required Widget super.child});

  @override
  RenderObject createRenderObject(BuildContext context) => _RenderMeasured();
}

class _RenderMeasured extends RenderProxyBox {
  double height = 0;

  @override
  void performLayout() {
    super.performLayout();
    height = size.height;
  }
}

/// Floats over the lower end of the transcript while the reader is away
/// from it; [unseen] marks that text arrived meanwhile.
class JumpToNewest extends StatelessWidget {
  const JumpToNewest({super.key, required this.unseen, required this.onTap});
  final bool unseen;
  final VoidCallback onTap;

  static const label = 'Jump to the newest message';

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    // A label, not a tooltip: a screen reader says it as the button's
    // name, and a long press has nothing to explain about an arrow.
    return Semantics(
      label: label,
      button: true,
      child: Material(
        color: scheme.surfaceContainerHigh,
        shape: const CircleBorder(),
        elevation: 2,
        child: IconButton(
          onPressed: onTap,
          icon: Badge(isLabelVisible: unseen, child: const Icon(Icons.arrow_downward)),
        ),
      ),
    );
  }
}

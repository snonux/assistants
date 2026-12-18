/// Parses the keys of one Vi command: [count] then a motion, an operator
/// with its own [count] and a motion or text object, or a command.
library;

import 'modal.dart';

/// A complete Vi command. [name] is the motion or command key ("gg" for
/// gg, "dd" style doubles have name == op); [object] is "i" or "a" with
/// [arg] the object's key; [arg] is also the character of f t F T r.
class ViCmd {
  const ViCmd(this.name, {this.count, this.op, this.object, this.arg = ''});

  final String name;
  final int? count;
  final String? op;
  final String? object;
  final String arg;

  int get n => count ?? 1;
}

/// Marks keys that can never become a command: the pending keys are
/// dropped.
const invalid = ViCmd('');

const _motions = {'h', 'j', 'k', 'l', 'w', 'b', 'e', 'W', 'B', 'E', '0', '^', '\$', 'G', ';'};
const _argMotions = {'f', 't', 'F', 'T'};
const _normalCommands = {
  'x', 'X', 'D', 'C', 's', 'S', 'Y', 'p', 'P', 'J', 'u', '^R', '.', //
  'i', 'a', 'I', 'A', 'o', 'O', 'v', 'V',
};
const _visualCommands = {'d', 'x', 'y', 'c', 's', 'v', 'V'};
const _objects = {'w', '"', '(', ')', 'b', '[', ']', '{', '}'};

String _name(ModalKey k) => k.ctrl ? '^${k.key.toUpperCase()}' : k.key;

/// The command [keys] spell, null while they are incomplete, or
/// [invalid].
ViCmd? parseVi(List<ModalKey> keys, {required bool visual}) {
  var (count, p) = _count(keys, 0);
  if (p >= keys.length) return null;
  final k = _name(keys[p++]);
  if (!visual && (k == 'd' || k == 'c' || k == 'y')) {
    final (c2, q) = _count(keys, p);
    if (q >= keys.length) return null;
    final total = (count == null && c2 == null) ? null : (count ?? 1) * (c2 ?? 1);
    final k2 = _name(keys[q]);
    if (k2 == k) return ViCmd(k, count: total, op: k);
    return _motionOrObject(keys, q + 1, k2, total, op: k, objects: true);
  }
  if (visual && (k == 'i' || k == 'a')) return _motionOrObject(keys, p, k, count, objects: true);
  if (_motions.contains(k) || _argMotions.contains(k) || k == 'g') {
    return _motionOrObject(keys, p, k, count, objects: false);
  }
  if (k == 'r' && !visual) return _withArg(keys, p, (a) => ViCmd('r', count: count, arg: a));
  return (visual ? _visualCommands : _normalCommands).contains(k) ? ViCmd(k, count: count) : invalid;
}

/// The motion or text object starting with key [k] (at keys[p - 1]).
ViCmd? _motionOrObject(List<ModalKey> keys, int p, String k, int? count, {String? op, required bool objects}) {
  if (_motions.contains(k)) return ViCmd(k, count: count, op: op);
  if (_argMotions.contains(k)) return _withArg(keys, p, (a) => ViCmd(k, count: count, op: op, arg: a));
  if (k == 'g') {
    return _withArg(keys, p, (a) => a == 'g' ? ViCmd('gg', count: count, op: op) : invalid);
  }
  if (objects && (k == 'i' || k == 'a')) {
    return _withArg(
      keys,
      p,
      (a) => _objects.contains(a) ? ViCmd('obj', count: count, op: op, object: k, arg: a) : invalid,
    );
  }
  return invalid;
}

ViCmd? _withArg(List<ModalKey> keys, int p, ViCmd Function(String) make) {
  if (p >= keys.length) return null;
  final k = keys[p];
  return k.isChar ? make(k.key) : invalid;
}

/// A count at [p] ("0" only continues one), and where it ends.
(int?, int) _count(List<ModalKey> keys, int p) {
  int? count;
  while (p < keys.length && keys[p].isDigit && (count != null || keys[p].key != '0')) {
    count = (count ?? 0) * 10 + int.parse(keys[p].key);
    if (count > 9999) count = 9999;
    p++;
  }
  return (count, p);
}

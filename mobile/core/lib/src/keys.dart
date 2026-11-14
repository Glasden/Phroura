import 'dart:convert';
import 'dart:typed_data';
import 'package:dartssh2/dartssh2.dart';
import 'package:pinenacl/ed25519.dart' as nacl;

/// A key pair made on the device. The private half never leaves it.
class GeneratedKey {
  const GeneratedKey(this.privatePem, this.publicLine);

  /// OpenSSH private key, no passphrase.
  final String privatePem;

  /// One authorized_keys line: `ssh-ed25519 <base64> <comment>`.
  final String publicLine;
}

/// Makes an ed25519 key pair. The comment ends up in authorized_keys, where it
/// is how the user finds the line to revoke.
GeneratedKey generateEd25519(String comment) {
  final signing = nacl.SigningKey.generate();
  final public = Uint8List.fromList(signing.verifyKey.asTypedList);
  final private = Uint8List.fromList(signing.asTypedList);
  final pair = OpenSSHEd25519KeyPair(public, private, comment);
  return GeneratedKey(pair.toPem(), publicLineOf(pair.toPem(), comment));
}

/// The authorized_keys line of a private key in OpenSSH format.
String publicLineOf(String privatePem, String comment) {
  final pair = SSHKeyPair.fromPem(privatePem).first;
  final blob = base64.encode(pair.toPublicKey().encode());
  return '${pair.name} $blob $comment';
}

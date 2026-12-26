import CryptoKit
import Foundation
import Security

/// Seals the key of the vault with one that cannot leave this device. It lives in the Secure Enclave;
/// where there is none, such as the simulator, in the Keychain.
enum Guard {
    private static let tag = Data("app.vholta.guard".utf8), account = "vholta-guard"
    private static let how = SecKeyAlgorithm.eciesEncryptionCofactorVariableIVX963SHA256AESGCM
    private static let lock = NSLock()
    private static let enclave: UInt8 = 1, keychain: UInt8 = 2

    static func protect(_ secret: Data) throws -> Data {
        lock.lock()
        defer { lock.unlock() }
        if let key = chipKey(make: true), let pub = SecKeyCopyPublicKey(key), let box = SecKeyCreateEncryptedData(pub, how, secret as CFData, nil) {
            return Data([enclave]) + (box as Data)
        }
        return Data([keychain]) + (try AES.GCM.seal(secret, using: plainKey(make: true)).combined!)
    }

    static func unprotect(_ box: Data) throws -> Data {
        lock.lock()
        defer { lock.unlock() }
        let rest = Data(box.dropFirst())
        switch box.first {
        case enclave:
            guard let key = chipKey(make: false), let out = SecKeyCreateDecryptedData(key, how, rest as CFData, nil) else { throw Failed("no_key") }
            return out as Data
        case keychain:
            return try AES.GCM.open(AES.GCM.SealedBox(combined: rest), using: plainKey(make: false))
        default: throw Failed("no_key")
        }
    }

    private static func chipKey(make: Bool) -> SecKey? {
        let ask: [CFString: Any] = [kSecClass: kSecClassKey, kSecAttrApplicationTag: tag, kSecAttrKeyType: kSecAttrKeyTypeECSECPrimeRandom, kSecReturnRef: true]
        var found: CFTypeRef?
        if SecItemCopyMatching(ask as CFDictionary, &found) == errSecSuccess, let found { return (found as! SecKey) }
        guard make, SecureEnclave.isAvailable,
              let who = SecAccessControlCreateWithFlags(nil, kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly, .privateKeyUsage, nil) else { return nil }
        return SecKeyCreateRandomKey([
            kSecAttrKeyType: kSecAttrKeyTypeECSECPrimeRandom, kSecAttrKeySizeInBits: 256, kSecAttrTokenID: kSecAttrTokenIDSecureEnclave,
            kSecPrivateKeyAttrs: [kSecAttrIsPermanent: true, kSecAttrApplicationTag: tag, kSecAttrAccessControl: who] as [CFString: Any],
        ] as [CFString: Any] as CFDictionary, nil)
    }

    private static func plainKey(make: Bool) throws -> SymmetricKey {
        let one: [CFString: Any] = [kSecClass: kSecClassGenericPassword, kSecAttrService: account, kSecAttrAccount: account]
        var found: CFTypeRef?
        if SecItemCopyMatching(one.merging([kSecReturnData: true]) { $1 } as CFDictionary, &found) == errSecSuccess, let raw = found as? Data {
            return SymmetricKey(data: raw)
        }
        guard make else { throw Failed("no_key") }
        let key = SymmetricKey(size: .bits256)
        let add = one.merging([kSecValueData: key.withUnsafeBytes { Data($0) }, kSecAttrAccessible: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly]) { $1 }
        let status = SecItemAdd(add as CFDictionary, nil)
        guard status == errSecSuccess else { throw Failed("keychain \(status)") }
        return key
    }
}

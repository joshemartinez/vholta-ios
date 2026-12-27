import CryptoKit
import Foundation
import LocalAuthentication
import Security

/// Seals the key of the vault with one that cannot leave this device. It lives in the Secure Enclave;
/// where there is none, such as the simulator, in the Keychain.
enum Guard {
    private static let tag = Data("app.vholta.guard".utf8), account = "vholta-guard"
    private static let how = SecKeyAlgorithm.eciesEncryptionCofactorVariableIVX963SHA256AESGCM
    private static let lock = NSLock()
    private static let enclave: UInt8 = 1, keychain: UInt8 = 2

    // This item is separate from the key used for accounts without a password.
    private static var biometricItem: [CFString: Any] {
        [kSecClass: kSecClassGenericPassword, kSecAttrService: "app.vholta.biometric",
         kSecAttrAccount: "vault", kSecAttrSynchronizable: false]
    }

    static var biometry: String {
        let context = LAContext()
        _ = context.canEvaluatePolicy(.deviceOwnerAuthenticationWithBiometrics, error: nil)
        switch context.biometryType {
        case .faceID: return "Face ID"
        case .touchID: return "Touch ID"
        default: return ""
        }
    }

    static func saveBiometric(_ key: Data) throws {
        guard key.count == 32,
              LAContext().canEvaluatePolicy(.deviceOwnerAuthenticationWithBiometrics, error: nil),
              let access = SecAccessControlCreateWithFlags(nil, kSecAttrAccessibleWhenPasscodeSetThisDeviceOnly,
                                                           .biometryCurrentSet, nil) else {
            throw Failed("biometric_unavailable")
        }
        try deleteBiometric()
        var item = biometricItem
        item[kSecAttrAccessControl] = access
        item[kSecValueData] = key
        guard SecItemAdd(item as CFDictionary, nil) == errSecSuccess else { throw Failed("biometric_unavailable") }
        // Verify the protected read before the engine commits the new slot.
        do {
            guard try loadBiometric() == key else { throw Failed("biometric_unavailable") }
        } catch {
            try? deleteBiometric()
            throw error
        }
    }

    static func loadBiometric() throws -> Data {
        let context = LAContext()
        context.localizedFallbackTitle = ""
        context.localizedReason = Bundle.main.object(forInfoDictionaryKey: "NSFaceIDUsageDescription") as? String ?? "Unlock Vholta"
        guard context.canEvaluatePolicy(.deviceOwnerAuthenticationWithBiometrics, error: nil) else {
            throw Failed("biometric_unavailable")
        }
        var query = biometricItem
        query[kSecUseAuthenticationContext] = context
        query[kSecReturnData] = true
        var out: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &out)
        if status == errSecUserCanceled { throw Failed("biometric_cancelled") }
        guard status == errSecSuccess, let key = out as? Data, key.count == 32 else {
            throw Failed("biometric_unavailable")
        }
        return key
    }

    static func deleteBiometric() throws {
        let status = SecItemDelete(biometricItem as CFDictionary)
        guard status == errSecSuccess || status == errSecItemNotFound else { throw Failed("biometric_unavailable") }
    }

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

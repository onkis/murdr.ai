import Foundation
import Security

/// Minimal Keychain wrapper for the one thing that genuinely needs it: the
/// signed-in sessions (`ServerListStore`).
///
/// `kSecAttrAccessibleAfterFirstUnlock` rather than `...WhenUnlocked` so a
/// stream that reconnects while the device is locked can still authenticate.
enum KeychainStore {
    enum Account: String {
        case serverList = "ai.murdr.app.serverList"
        // One session, from before the server list. Read once, to migrate it.
        case sessionCookie = "ai.murdr.app.sessionCookie"
        case sessionExpiry = "ai.murdr.app.sessionExpiry"
        case sessionServer = "ai.murdr.app.sessionServer"
    }

    static func save(_ value: String, for account: Account) {
        let data = Data(value.utf8)
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrAccount as String: account.rawValue,
        ]
        let attributes: [String: Any] = [
            kSecValueData as String: data,
            kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlock,
        ]

        // Update if present, add if not — SecItemAdd fails with errSecDuplicateItem.
        let status = SecItemUpdate(query as CFDictionary, attributes as CFDictionary)
        if status == errSecItemNotFound {
            SecItemAdd(query.merging(attributes) { current, _ in current } as CFDictionary, nil)
        }
    }

    static func read(_ account: Account) -> String? {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrAccount as String: account.rawValue,
            kSecReturnData as String: true,
            kSecMatchLimit as String: kSecMatchLimitOne,
        ]
        var item: CFTypeRef?
        guard SecItemCopyMatching(query as CFDictionary, &item) == errSecSuccess,
              let data = item as? Data else { return nil }
        return String(decoding: data, as: UTF8.self)
    }

    static func delete(_ account: Account) {
        SecItemDelete([
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrAccount as String: account.rawValue,
        ] as CFDictionary)
    }
}

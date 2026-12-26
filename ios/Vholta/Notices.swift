import UserNotifications
import UIKit

/// Notifications. This device makes them: there is no server that could send any.
final class Notices: NSObject, UNUserNotificationCenterDelegate {
    static let shared = Notices()
    private static var center: UNUserNotificationCenter { .current() }

    func start() {
        Self.center.delegate = self
        refresh()
    }

    /// The page asks whether they are allowed and cannot wait for the answer.
    func refresh() {
        Self.center.getNotificationSettings { s in
            DispatchQueue.main.async { Host.shared.page?.allowed("notices", s.authorizationStatus == .authorized || s.authorizationStatus == .provisional) }
        }
    }

    #if DEBUG
    private static let options: UNAuthorizationOptions = ProcessInfo.processInfo.environment["VHOLTA_TEST"] == nil ? [.alert, .sound] : [.alert, .sound, .provisional] // without a question
    #else
    private static let options: UNAuthorizationOptions = [.alert, .sound]
    #endif

    func ask() {
        Self.center.requestAuthorization(options: Self.options) { _, _ in self.refresh() }
    }

    static func show(title: String, text: String, tag: String) {
        let c = UNMutableNotificationContent()
        c.title = title
        c.body = text
        c.sound = .default
        c.threadIdentifier = tag
        c.userInfo = ["tag": tag]
        center.add(UNNotificationRequest(identifier: UUID().uuidString, content: c, trigger: nil))
    }

    static func clear() { center.removeAllDeliveredNotifications() }

    func userNotificationCenter(_: UNUserNotificationCenter, willPresent _: UNNotification) async -> UNNotificationPresentationOptions { [.banner, .sound] }

    func userNotificationCenter(_: UNUserNotificationCenter, didReceive r: UNNotificationResponse) async {
        if let tag = r.notification.request.content.userInfo["tag"] as? String { Engine.tell("open", tag) }
    }
}

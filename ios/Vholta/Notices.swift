import UserNotifications
import UIKit

/// Notifications. This device makes them: there is no server that could send any.
final class Notices: NSObject, UNUserNotificationCenterDelegate {
    static let shared = Notices()
    private static var center: UNUserNotificationCenter { .current() }
    private static let category = "vholta.message", read = "vholta.read"

    private struct Message: Decodable {
        let space, room, id: String
        let title, text: String?
        let sound: Bool
    }

    func start() {
        Self.center.delegate = self
        let action = UNNotificationAction(identifier: Self.read, title: NSLocalizedString("Mark as read", comment: "Notification action"), options: [])
        Self.center.setNotificationCategories([UNNotificationCategory(identifier: Self.category, actions: [action], intentIdentifiers: [], options: [])])
        refresh()
    }

    /// The page asks whether they are allowed and cannot wait for the answer.
    func refresh() {
        Self.center.getNotificationSettings { s in
            DispatchQueue.main.async { Host.shared.page?.allowed("notices", s.authorizationStatus == .authorized || s.authorizationStatus == .provisional) }
        }
    }

    #if DEBUG
    private static let options: UNAuthorizationOptions = ProcessInfo.processInfo.environment["VHOLTA_TEST"] == nil ? [.alert, .sound, .badge] : [.alert, .sound, .badge, .provisional] // without a question
    #else
    private static let options: UNAuthorizationOptions = [.alert, .sound, .badge]
    #endif

    func ask() {
        Self.center.requestAuthorization(options: Self.options) { _, _ in self.refresh() }
    }

    func message(_ data: Data) {
        guard UIApplication.shared.applicationState != .active,
              let m = try? JSONDecoder().decode(Message.self, from: data) else { return }
        let room = m.space + "/" + m.room
        let c = UNMutableNotificationContent()
        c.title = m.title ?? "Vholta"
        c.body = m.text?.isEmpty == false ? (m.text ?? "") : NSLocalizedString("New message", comment: "Hidden preview")
        c.sound = m.sound ? .default : nil
        c.threadIdentifier = room
        c.categoryIdentifier = Self.category
        c.userInfo = ["tag": room + "/" + m.id, "destination": [m.space, m.room, m.id]]
        Self.center.add(UNNotificationRequest(identifier: m.id, content: c, trigger: nil))
    }

    #if DEBUG
    static func deliveredForTest(_ done: @escaping (String) -> Void) {
        center.getDeliveredNotifications { list in
            let items = list.map { notice in
                let c = notice.request.content
                return ["id": notice.request.identifier, "room": c.threadIdentifier, "category": c.categoryIdentifier,
                        "title": c.title, "text": c.body, "tag": c.userInfo["tag"] as? String ?? ""]
            }
            done(Page.json(items))
        }
    }
    #endif

    func update(_ data: Data) {
        guard let event = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let type = event["t"] as? String else { return }
        if type == "wiped" { Self.clear(); return }
        if type == "space.gone", let space = event["d"] as? String {
            Self.remove(room: space + "/", prefix: true)
            return
        }
        guard let d = event["d"] as? [String: Any], let space = d["space"] as? String else { return }
        if type == "msg.del", let ids = d["ids"] as? [String] {
            Self.center.removeDeliveredNotifications(withIdentifiers: ids)
        } else if type == "unread", (d["n"] as? Int ?? 0) == 0, let ch = d["ch"] as? String {
            Self.remove(room: space + "/" + ch)
        } else if type == "thread", let thread = d["thread"] as? [String: Any], (thread["unread"] as? Int ?? 0) == 0,
                  let ch = thread["ch"] as? String, let id = thread["id"] as? String {
            Self.remove(room: space + "/" + ch + "/" + id)
        }
    }

    private static func remove(room: String, prefix: Bool = false) {
        center.getDeliveredNotifications { list in
            let ids = list.compactMap { notice -> String? in
                let thread = notice.request.content.threadIdentifier
                return (prefix ? thread.hasPrefix(room) : thread == room) ? notice.request.identifier : nil
            }
            if !ids.isEmpty { center.removeDeliveredNotifications(withIdentifiers: ids) }
        }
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

    static func badge(_ count: Int) { center.setBadgeCount(max(0, count), withCompletionHandler: nil) }

    static func clear() {
        center.removeAllDeliveredNotifications()
        center.removeAllPendingNotificationRequests()
        badge(0)
    }

    func userNotificationCenter(_: UNUserNotificationCenter, willPresent _: UNNotification) async -> UNNotificationPresentationOptions { [.banner, .sound] }

    func userNotificationCenter(_: UNUserNotificationCenter, didReceive r: UNNotificationResponse) async {
        let info = r.notification.request.content.userInfo
        if r.actionIdentifier == Self.read, let args = info["destination"] as? [String], args.count == 3,
           let data = try? JSONEncoder().encode(args) {
            _ = try? Engine.ask("readNotice", data)
        } else if r.actionIdentifier == UNNotificationDefaultActionIdentifier, let tag = info["tag"] as? String {
            DispatchQueue.main.async { Host.shared.page?.openNotice(tag) }
        }
    }
}

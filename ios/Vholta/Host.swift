import Network
import UIKit

/// Holds what lives as long as Vholta does: the engine, the page and the radio.
final class Host {
    static let shared = Host()

    private(set) var page: Page!
    let radio = Radio()
    weak var screen: Screen?
    private let watch = NWPathMonitor()
    private let touch = NSLock()
    private var touchedAt = ProcessInfo.processInfo.systemUptime

    /// Starts the engine once.
    func run() {
        guard page == nil else { return }
        signal(SIGPIPE, SIG_IGN) // Tor also writes to connections that others have closed
        Engine.connect()
        let files = FileManager.default
        var home = files.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
        let cache = files.urls(for: .cachesDirectory, in: .userDomainMask)[0].appendingPathComponent("files")
        try? files.createDirectory(at: home, withIntermediateDirectories: true)
        var apart = URLResourceValues()
        apart.isExcludedFromBackup = true // what is said here does not go to iCloud
        try? home.setResourceValues(apart)
        let start = ["data": home.path, "lib": "", "cache": cache.path, "device": UIDevice.current.name, "zone": TimeZone.current.identifier]
        do { _ = try Engine.ask("start", JSONSerialization.data(withJSONObject: start)) } catch { fatalError("Vholta could not start: \(error)") }
        page = Page()
        var firstPath = true
        watch.pathUpdateHandler = { path in
            defer { firstPath = false }
            Engine.tell(!firstPath && path.status == .satisfied ? "awake" : "net")
        }
        watch.start(queue: .global())
    }

    func touched() {
        touch.lock()
        touchedAt = ProcessInfo.processInfo.systemUptime
        touch.unlock()
    }

    private func idle() -> Int {
        touch.lock()
        defer { touch.unlock() }
        return Int((ProcessInfo.processInfo.systemUptime - touchedAt) * 1000)
    }

    // What the engine can ask for

    func answer(_ what: String, _ data: Data) throws -> Data {
        var text: String { String(decoding: data, as: UTF8.self) }
        func list() -> [String] { (try? JSONDecoder().decode([String].self, from: data)) ?? [] }
        switch what {
        case "events": page?.events(text)
        case "systemCall": DispatchQueue.main.async { SystemCalls.shared.receive(data) }
        case "messageNotice": DispatchQueue.main.async { Notices.shared.message(data) }
        case "noticeUpdate": DispatchQueue.main.async { Notices.shared.update(data) }
        case "clearNotices": DispatchQueue.main.async { Notices.clear() }
        case "nets": return Data(Self.networks().utf8)
        case "protect": return try Guard.protect(data)
        case "unprotect": return try Guard.unprotect(data)
        case "biometry": return Data(Guard.biometry.utf8)
        case "biometric.save": try Guard.saveBiometric(data)
        case "biometric.load": return try Guard.loadBiometric()
        case "biometric.delete": try Guard.deleteBiometric()
        case "idle": return Data(String(idle()).utf8)
        case "tor":
            if !vhTorStart(text) { throw Failed("tor_failed") }
        case "url":
            guard let url = URL(string: text), ["http", "https"].contains(url.scheme) else { break }
            DispatchQueue.main.async { UIApplication.shared.open(url) }
        case "notify":
            let n = list()
            if n.count == 3 { Notices.show(title: n[0], text: n[1], tag: n[2]) }
        case "save": try needScreen().save(URL(fileURLWithPath: text))
        case "pick": return Data(try needScreen().pick(URL(fileURLWithPath: text)).utf8)
        case "quit": DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) { exit(0) }
        case "hide", "tray": break // there is nothing like that here
        case let bt where bt.hasPrefix("bt."): return try radio.answer(String(bt.dropFirst(3)), data)
        default: throw Failed("unknown \(what)")
        }
        return Data()
    }

    private func needScreen() throws -> Screen {
        guard let s = onMain({ screen }) else { throw Failed("no_window") }
        return s
    }

    /// Networks where somebody we know can be: not those of the phone company, nor a VPN.
    private static func networks() -> String {
        var first: UnsafeMutablePointer<ifaddrs>?
        guard getifaddrs(&first) == 0 else { return "" }
        defer { freeifaddrs(first) }
        var out: [String] = []
        for one in sequence(first: first, next: { $0?.pointee.ifa_next }) {
            guard let i = one?.pointee, let addr = i.ifa_addr, let mask = i.ifa_netmask, addr.pointee.sa_family == UInt8(AF_INET),
                  i.ifa_flags & UInt32(IFF_UP) != 0 else { continue }
            let name = String(cString: i.ifa_name)
            guard ["en", "bridge", "ap"].contains(where: name.hasPrefix) else { continue }
            let ip = addr.withMemoryRebound(to: sockaddr_in.self, capacity: 1) { $0.pointee.sin_addr }
            let bits = mask.withMemoryRebound(to: sockaddr_in.self, capacity: 1) { $0.pointee.sin_addr.s_addr.nonzeroBitCount }
            out.append("\(String(cString: inet_ntoa(ip)))/\(bits)")
        }
        return out.joined(separator: " ")
    }
}

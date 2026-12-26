import Foundation

/// Something that went wrong, in a word that the page can translate.
struct Failed: LocalizedError {
    let why: String
    init(_ why: String) { self.why = why }
    var errorDescription: String? { why }
}

/// The engine, written in Go. Both sides talk with a name and some bytes.
enum Engine {
    private static let work = DispatchQueue(label: "vholta.work", qos: .userInitiated, attributes: .concurrent)

    /// Asks the engine. It may take long: never on the main thread.
    static func ask(_ what: String, _ data: Data = Data()) throws -> Data {
        var size: Int32 = 0
        var name = Array(what.utf8CString), bytes = [UInt8](data)
        guard let out = vhDown(&name, &bytes, Int32(bytes.count), &size), size > 0 else { throw Failed("internal") }
        defer { free(out) }
        let all = Data(bytes: out, count: Int(size))
        guard all.first == UInt8(ascii: "+") else { throw Failed(String(decoding: all.dropFirst(), as: UTF8.self)) }
        return Data(all.dropFirst())
    }

    /// Passes a notice on, from any thread.
    static func tell(_ what: String, _ text: String = "") { tell(what, Data(text.utf8)) }
    static func tell(_ what: String, _ data: Data) { later { _ = try? ask(what, data) } }

    static func later(_ what: @escaping () -> Void) { work.async(execute: what) }

    /// The engine calls us from any of its threads.
    static func connect() {
        vhUse { what, data, n, size in
            guard let what, let size else { return nil }
            let bytes = data.map { Data(bytes: $0, count: Int(n)) } ?? Data()
            var out = Data("+".utf8)
            do { out.append(try Host.shared.answer(String(cString: what), bytes)) } catch { out = Data("-\(error.localizedDescription)".utf8) }
            guard let copy = malloc(out.count) else { return nil }
            out.copyBytes(to: copy.assumingMemoryBound(to: UInt8.self), count: out.count)
            size.pointee = Int32(out.count)
            return copy
        }
    }
}

/// Runs something on the main thread and waits for it.
func onMain<T>(_ what: () throws -> T) rethrows -> T {
    Thread.isMainThread ? try what() : try DispatchQueue.main.sync(execute: what)
}

/// Waits for an answer that somebody will give later. Never on the main thread.
final class Later<T> {
    private let gate = DispatchSemaphore(value: 0)
    private let lock = NSLock()
    private var result: Result<T, Error>?

    func give(_ r: Result<T, Error>) {
        lock.lock()
        defer { lock.unlock() }
        guard result == nil else { return }
        result = r
        gate.signal()
    }

    func wait(_ seconds: TimeInterval? = nil) throws -> T {
        if gate.wait(timeout: seconds.map { .now() + $0 } ?? .distantFuture) == .timedOut { give(.failure(Failed("timeout"))) }
        lock.lock()
        defer { lock.unlock() }
        return try result!.get()
    }
}

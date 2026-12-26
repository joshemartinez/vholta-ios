import CoreBluetooth
import Foundation

/// Bluetooth. Phones call each other through a channel of Low Energy (L2CAP). Nothing is paired: who is
/// who, and the encryption, are the business of the engine.
///
/// Android announces us with some bytes of a "manufacturer", which iOS can hear but not say. What iOS can
/// say is a list of services, so our 16 bytes go in the number of one, next to a short one that marks them.
final class Radio: NSObject {
    private static let marker = CBUUID(string: "FFF7"), company: [UInt8] = [0xFF, 0xFF]
    private static let full = 22 // what the engine expects; the end is the address of computers

    static var allowed: Bool { CBManager.authorization == .allowedAlways }

    private let q = DispatchQueue(label: "vholta.bluetooth")
    private var central: CBCentralManager?
    private var door: CBPeripheralManager?
    private var psm: CBL2CAPPSM = 0
    private var opening: Later<Int>?
    private var said: [Data] = [], turn = 0, clock: DispatchSourceTimer?
    private var scanning = false, hidden = false
    private var heard: [UUID: (who: CBPeripheral, at: TimeInterval)] = [:]
    private var calls: [UUID: (psm: CBL2CAPPSM, answer: Later<Int>)] = [:]
    private var pipes = Set<Pipe>()

    /// iOS asks the person the first time that Bluetooth is used.
    func ask() { q.async { self.wake() } }

    private func wake() {
        guard central == nil else { return }
        central = CBCentralManager(delegate: self, queue: q, options: [CBCentralManagerOptionShowPowerAlertKey: false])
        door = CBPeripheralManager(delegate: self, queue: q, options: [CBPeripheralManagerOptionShowPowerAlertKey: false])
    }

    func answer(_ what: String, _ data: Data) throws -> Data {
        let text = String(decoding: data, as: UTF8.self)
        switch what {
        case "state": return Data(q.sync(execute: state).utf8)
        case "off": q.sync(execute: off)
        case "listen": return Data(String(try listen()).utf8)
        case "announce": q.sync { announce(data) }
        case "scan": q.sync(execute: scan)
        case "dial":
            let p = text.split(separator: " ")
            guard p.count == 2, let id = UUID(uuidString: String(p[0])), let n = CBL2CAPPSM(p[1]) else { throw Failed("bad_address") }
            return Data(String(try dial(id, n)).utf8)
        default: throw Failed("unknown bt.\(what)")
        }
        return Data()
    }

    private func state() -> String {
        if Self.allowed { wake() }
        guard let central else { return "ho" } // we cannot know until we are allowed to ask
        if central.state == .unsupported { return "" }
        return "h" + (central.state == .poweredOn ? "o" : "") + (Self.allowed ? "a" : "")
    }

    private func off() {
        clock?.cancel()
        clock = nil
        said = []
        if door?.state == .poweredOn {
            door?.stopAdvertising()
            if psm != 0 { door?.unpublishL2CAPChannel(psm) }
        }
        psm = 0
        if central?.state == .poweredOn { central?.stopScan() }
        scanning = false
        heard = [:]
    }

    // Being called

    private func listen() throws -> Int {
        let l: Later<Int>? = try q.sync {
            guard let door, door.state == .poweredOn else { throw Failed("bluetooth_off") }
            if psm != 0 { return nil }
            if let opening { return opening }
            let l = Later<Int>()
            opening = l
            door.publishL2CAPChannel(withEncryption: false)
            return l
        }
        return try l?.wait(6) ?? q.sync { Int(psm) }
    }

    // Being found

    private func announce(_ raw: Data) {
        var list: [Data] = [], rest = raw[...]
        while rest.count >= 2 {
            let n = Int(rest.removeFirst()) << 8 | Int(rest.removeFirst())
            list.append(Data(rest.prefix(16)))
            rest = rest.dropFirst(n)
        }
        list = list.filter { $0.count == 16 }
        guard list != said else { return }
        said = list
        clock?.cancel()
        clock = nil
        say()
        guard list.count > 1 else { return } // only one fits at a time: they take turns
        let t = DispatchSource.makeTimerSource(queue: q)
        t.schedule(deadline: .now() + 4, repeating: 4)
        t.setEventHandler { [weak self] in self?.say() }
        t.resume()
        clock = t
    }

    private func say() {
        guard let door, door.state == .poweredOn else { return }
        door.stopAdvertising()
        guard !said.isEmpty else { return }
        turn += 1
        door.startAdvertising([CBAdvertisementDataServiceUUIDsKey: [Self.marker, CBUUID(data: said[turn % said.count])]])
    }

    // Finding

    private func scan() {
        guard let central, central.state == .poweredOn, !scanning else { return }
        // Behind other apps iOS only listens for what it is told to look for, which is other iPhones.
        central.scanForPeripherals(withServices: hidden ? [Self.marker] : nil, options: [CBCentralManagerScanOptionAllowDuplicatesKey: true])
        scanning = true
    }

    func behind(_ on: Bool) {
        q.async {
            self.hidden = on
            guard self.scanning else { return }
            self.scanning = false
            self.scan()
        }
    }

    // Calling

    private func dial(_ id: UUID, _ n: CBL2CAPPSM) throws -> Int {
        let l = Later<Int>()
        try q.sync {
            guard let central, central.state == .poweredOn else { throw Failed("bluetooth_off") }
            guard calls[id] == nil else { throw Failed("busy") }
            guard let who = heard[id]?.who ?? central.retrievePeripherals(withIdentifiers: [id]).first else { throw Failed("not_found") }
            calls[id] = (n, l)
            who.delegate = self
            central.connect(who)
        }
        do { return try l.wait(18) } catch {
            q.async { self.fail(id, error) }
            throw error
        }
    }

    private func fail(_ id: UUID, _ e: Error?) {
        guard let c = calls.removeValue(forKey: id) else { return }
        c.answer.give(.failure(e ?? Failed("bt_failed")))
        if let who = heard[id]?.who { central?.cancelPeripheralConnection(who) }
    }

    private func join(_ c: CBL2CAPChannel, _ end: @escaping () -> Void) -> Int? {
        guard let p = Pipe(c) else { return nil }
        p.end = { [weak self] in
            self?.q.async {
                self?.pipes.remove(p)
                end()
            }
        }
        pipes.insert(p)
        p.start()
        return Int(p.far)
    }
}

extension Radio: CBCentralManagerDelegate, CBPeripheralDelegate {
    func centralManagerDidUpdateState(_ c: CBCentralManager) {
        scanning = false
        Host.shared.page?.tellBluetooth()
        Engine.tell("bt")
    }

    func centralManager(_: CBCentralManager, didDiscover who: CBPeripheral, advertisementData a: [String: Any], rssi: NSNumber) {
        let now = ProcessInfo.processInfo.systemUptime
        if let last = heard[who.identifier]?.at, now - last < 2 { return }
        var head = "\(who.identifier.uuidString) \(rssi)", data: Data?
        if let m = a[CBAdvertisementDataManufacturerDataKey] as? Data, m.count > 2, Array(m.prefix(2)) == Self.company {
            data = Data(m.dropFirst(2))
            head += " deaf" // Androids do not understand how we announce ourselves
        } else if let list = a[CBAdvertisementDataServiceUUIDsKey] as? [CBUUID], list.contains(Self.marker), let long = list.first(where: { $0.data.count == 16 }) {
            data = long.data + Data(count: Self.full - 16)
        }
        guard let data else { return }
        if heard.count > 200 { heard = [:] }
        heard[who.identifier] = (who, now)
        Engine.tell("bt.heard", Data("\(head)\n".utf8) + data)
    }

    func centralManager(_: CBCentralManager, didConnect who: CBPeripheral) {
        if let c = calls[who.identifier] { who.openL2CAPChannel(c.psm) }
    }

    func centralManager(_: CBCentralManager, didFailToConnect who: CBPeripheral, error: Error?) { fail(who.identifier, error) }
    func centralManager(_: CBCentralManager, didDisconnectPeripheral who: CBPeripheral, error: Error?) { fail(who.identifier, error) }

    func peripheral(_ who: CBPeripheral, didOpen channel: CBL2CAPChannel?, error: Error?) {
        guard let channel, let fd = join(channel, { [weak self] in self?.central?.cancelPeripheralConnection(who) }) else { return fail(who.identifier, error) }
        guard let c = calls.removeValue(forKey: who.identifier) else { return }
        c.answer.give(.success(fd))
    }
}

extension Radio: CBPeripheralManagerDelegate {
    func peripheralManagerDidUpdateState(_: CBPeripheralManager) {
        psm = 0
        said = []
        Engine.tell("bt")
    }

    func peripheralManager(_: CBPeripheralManager, didPublishL2CAPChannel n: CBL2CAPPSM, error: Error?) {
        if error == nil { psm = n }
        opening?.give(error.map { .failure($0) } ?? .success(Int(n)))
        opening = nil
    }

    func peripheralManager(_: CBPeripheralManager, didOpen channel: CBL2CAPChannel?, error _: Error?) {
        guard let channel, let fd = join(channel, {}) else { return }
        Engine.tell("bt.conn", "\(channel.peer.identifier.uuidString) \(fd)")
    }
}

/// Joins a Bluetooth channel with a connection that Go understands.
private final class Pipe: NSObject, StreamDelegate {
    let far: Int32
    var end: () -> Void = {}
    private let channel: CBL2CAPChannel, near: Int32
    private let q = DispatchQueue(label: "vholta.pipe")
    private var read: DispatchSourceRead?, paused = false
    private var left = [UInt8](), over = false

    init?(_ c: CBL2CAPChannel) {
        var pair: [Int32] = [-1, -1]
        guard c.inputStream != nil, c.outputStream != nil, socketpair(AF_UNIX, SOCK_STREAM, 0, &pair) == 0 else { return nil }
        channel = c
        near = pair[0]
        far = pair[1]
        var yes: Int32 = 1
        for fd in pair { setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &yes, socklen_t(MemoryLayout<Int32>.size)) }
        super.init()
    }

    func start() {
        for s in [channel.inputStream!, channel.outputStream!] as [Stream] { s.delegate = self }
        CFReadStreamSetDispatchQueue(channel.inputStream, q)
        CFWriteStreamSetDispatchQueue(channel.outputStream, q)
        channel.inputStream.open()
        channel.outputStream.open()
        let r = DispatchSource.makeReadSource(fileDescriptor: near, queue: q)
        r.setEventHandler { [weak self] in self?.fromGo() }
        r.setCancelHandler { [near] in close(near) }
        read = r
        r.resume()
    }

    func stream(_ s: Stream, handle e: Stream.Event) {
        switch e {
        case .hasBytesAvailable: toGo()
        case .hasSpaceAvailable: push()
        case .errorOccurred, .endEncountered: stop()
        default: break
        }
    }

    private func toGo() {
        var b = [UInt8](repeating: 0, count: 8 << 10)
        while !over, channel.inputStream.hasBytesAvailable {
            let n = channel.inputStream.read(&b, maxLength: b.count)
            if n <= 0 { return stop() }
            var at = 0
            while at < n { // Go reads at once, so this does not wait for long
                let k = b[at..<n].withUnsafeBytes { write(near, $0.baseAddress, $0.count) }
                if k <= 0 { return stop() }
                at += k
            }
        }
    }

    private func fromGo() {
        var b = [UInt8](repeating: 0, count: 8 << 10)
        let n = Darwin.read(near, &b, b.count)
        if n <= 0 { return stop() }
        left += b[..<n]
        push()
    }

    private func push() {
        while !over, !left.isEmpty, channel.outputStream.hasSpaceAvailable {
            let n = channel.outputStream.write(left, maxLength: left.count)
            if n < 0 { return stop() }
            if n == 0 { break }
            left.removeFirst(n)
        }
        // Go waits while the other side has not taken what there is.
        if !left.isEmpty, !paused { paused = true; read?.suspend() } else if left.isEmpty, paused { paused = false; read?.resume() }
    }

    private func stop() {
        guard !over else { return }
        over = true
        if paused { read?.resume() }
        read?.cancel()
        for s in [channel.inputStream!, channel.outputStream!] as [Stream] { s.delegate = nil; s.close() }
        end()
    }
}

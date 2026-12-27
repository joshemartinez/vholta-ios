import AVFoundation
import CallKit
import UIKit

/// The engine also delivers calls here, so a suspended web view needn't draw the incoming screen.
/// All provider callbacks and state changes run on the main queue.
final class SystemCalls: NSObject, CXProviderDelegate {
    static let shared = SystemCalls()

    private struct Event: Decodable {
        struct User: Decodable {
            let user: String
            let c: Bool?
        }
        struct Details: Decodable {
            let space: String
            let on, quiet, no, video: Bool?
            let from, caller: String?
            let users: [User]?
        }
        let t: String
        let d: Details?
        private enum CodingKeys: String, CodingKey { case t, d }
        init(from decoder: Decoder) throws {
            let fields = try decoder.container(keyedBy: CodingKeys.self)
            t = try fields.decode(String.self, forKey: .t)
            d = t == "ring" || t == "voice" ? try fields.decode(Details.self, forKey: .d) : nil
        }
    }

    private struct Incoming {
        let id = UUID()
        let space, from: String
        let update: CXCallUpdate
        var answering = false
    }

    private let provider: CXProvider
    private var current: Incoming?
    private var busy = false

    private override init() {
        let config = CXProviderConfiguration()
        config.supportedHandleTypes = [.generic]
        config.supportsVideo = true
        config.maximumCallGroups = 1
        config.maximumCallsPerCallGroup = 1
        config.includesCallsInRecents = false
        provider = CXProvider(configuration: config)
        super.init()
        provider.setDelegate(self, queue: .main)
    }

    func receive(_ data: Data) {
        guard let event = try? JSONDecoder().decode(Event.self, from: data) else { return }
        switch event.t {
        case "locked", "wiped", "voice.out", "voice.moved":
            finish(.remoteEnded)
        case "ring":
            guard let r = event.d else { return }
            if r.on == true {
                guard !busy, current == nil, r.quiet != true, let name = r.caller, let from = r.from else { return }
                let update = CXCallUpdate()
                update.remoteHandle = CXHandle(type: .generic, value: name)
                update.localizedCallerName = name
                update.hasVideo = r.video == true
                update.supportsHolding = false
                update.supportsGrouping = false
                update.supportsUngrouping = false
                update.supportsDTMF = false
                let call = Incoming(space: r.space, from: from, update: update)
                current = call
                provider.reportNewIncomingCall(with: call.id, update: update) { [weak self] error in
                    guard let self, self.current?.id == call.id, let error else { return }
                    self.current = nil
                    let reason = error as NSError
                    if reason.domain == CXErrorDomainIncomingCall,
                       [CXErrorCodeIncomingCallError.Code.filteredByDoNotDisturb.rawValue,
                        CXErrorCodeIncomingCallError.Code.filteredByBlockList.rawValue].contains(reason.code) {
                        Host.shared.page.callAction("dismiss", space: call.space)
                    } else {
                        Host.shared.page.callAction("fallback", space: call.space)
                    }
                }
                DispatchQueue.main.asyncAfter(deadline: .now() + 45) { [weak self] in
                    guard let self, self.current?.id == call.id, self.current?.answering == false else { return }
                    self.finish(.unanswered)
                    Host.shared.page.callAction("dismiss", space: call.space)
                }
            } else if let call = current, call.space == r.space, !call.answering, r.no != true {
                finish(.remoteEnded)
            }
        case "voice":
            guard let call = current, let d = event.d, call.space == d.space else { return }
            guard let user = d.users?.first(where: { $0.user == call.from }) else {
                if !call.answering { finish(.remoteEnded) }
                return
            }
            if call.update.hasVideo != (user.c == true) {
                call.update.hasVideo = user.c == true
                provider.reportCall(with: call.id, updated: call.update)
            }
        default: break
        }
    }

    func calling(_ on: Bool) {
        busy = on
        if !on || current?.answering == false { finish(.remoteEnded) }
    }

    private func finish(_ reason: CXCallEndedReason) {
        guard let call = current else { return }
        current = nil
        provider.reportCall(with: call.id, endedAt: Date(), reason: reason)
    }

    func providerDidReset(_ provider: CXProvider) {
        guard let call = current else { return }
        current = nil
        Host.shared.page.callAction("end", space: call.space)
    }

    func provider(_ provider: CXProvider, perform action: CXAnswerCallAction) {
        guard let call = current, call.id == action.callUUID, !call.answering else { action.fail(); return }
        current?.answering = true
        do {
            try AVAudioSession.sharedInstance().setCategory(.playAndRecord, mode: .voiceChat)
        } catch {
            action.fail()
            finish(.failed)
            Host.shared.page.callAction("fallback", space: call.space)
            return
        }
        Host.shared.page.callAction("answer", space: call.space) { [weak self] joined in
            guard let self, self.current?.id == call.id else { action.fail(); return }
            if joined {
                action.fulfill()
            } else {
                action.fail()
                self.finish(.failed)
            }
        }
    }

    func provider(_ provider: CXProvider, perform action: CXEndCallAction) {
        guard let call = current, call.id == action.callUUID else { action.fail(); return }
        current = nil
        Host.shared.page.callAction("end", space: call.space) { handled in
            if !handled {
                if call.answering { Engine.tell("call", "LeaveVoice\n[]") }
                else { Engine.tell("call", "Ring\n[\(Page.json(call.space)),false,true]") }
            }
            action.fulfill()
        }
    }

    func provider(_ provider: CXProvider, perform action: CXSetMutedCallAction) {
        guard let call = current, call.id == action.callUUID, call.answering else { action.fail(); return }
        Host.shared.page.callAction(action.isMuted ? "mute" : "unmute", space: call.space) { ok in
            if ok { action.fulfill() } else { action.fail() }
        }
    }

    func provider(_ provider: CXProvider, didActivate audioSession: AVAudioSession) {
        if let call = current { Host.shared.page.callAction("audio", space: call.space) }
    }

    func provider(_ provider: CXProvider, timedOutPerforming action: CXAction) {
        guard let call = current, let action = action as? CXCallAction, action.callUUID == call.id else { return }
        finish(.failed)
        Host.shared.page.callAction("end", space: call.space)
    }
}

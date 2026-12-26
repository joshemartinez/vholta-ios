import BackgroundTasks
import UIKit

@main
final class Main: UIResponder, UIApplicationDelegate {
    private static let refresh = "app.vholta.refresh"

    func application(_: UIApplication, didFinishLaunchingWithOptions _: [UIApplication.LaunchOptionsKey: Any]?) -> Bool {
        Host.shared.run()
        Notices.shared.start()
        // Once in a while iOS lets us look for messages. It decides when, and for how long.
        BGTaskScheduler.shared.register(forTaskWithIdentifier: Self.refresh, using: .main) { task in
            Self.plan()
            var over = false
            let end = { (ok: Bool) in
                if !over { over = true; task.setTaskCompleted(success: ok) }
            }
            task.expirationHandler = { DispatchQueue.main.async { end(true) } }
            DispatchQueue.main.asyncAfter(deadline: .now() + 25) { end(true) }
        }
        return true
    }

    static func plan() {
        let next = BGAppRefreshTaskRequest(identifier: refresh)
        next.earliestBeginDate = Date(timeIntervalSinceNow: 15 * 60)
        try? BGTaskScheduler.shared.submit(next)
    }

    func application(_: UIApplication, configurationForConnecting s: UISceneSession, options _: UIScene.ConnectionOptions) -> UISceneConfiguration {
        let c = UISceneConfiguration(name: nil, sessionRole: s.role)
        c.delegateClass = Scene.self
        return c
    }
}

/// It notices that somebody is there.
final class Window: UIWindow {
    override func sendEvent(_ event: UIEvent) {
        Host.shared.touched()
        super.sendEvent(event)
    }
}

final class Scene: UIResponder, UIWindowSceneDelegate {
    var window: UIWindow?
    private var last = UIBackgroundTaskIdentifier.invalid
    private var finish: DispatchWorkItem?

    func scene(_ scene: UIScene, willConnectTo _: UISceneSession, options: UIScene.ConnectionOptions) {
        guard let scene = scene as? UIWindowScene else { return }
        let w = Window(windowScene: scene)
        w.rootViewController = Screen()
        w.backgroundColor = Screen.dark
        w.makeKeyAndVisible()
        window = w
    }

    func sceneDidBecomeActive(_: UIScene) {
        Host.shared.touched()
        Host.shared.page.seen(true)
        Notices.clear()
        Notices.shared.refresh()
        Engine.tell("bt") // it may have been allowed in the settings
    }

    func sceneWillResignActive(_: UIScene) { Host.shared.page.seen(false) }

    func sceneDidEnterBackground(_: UIScene) {
        Main.plan()
        Host.shared.radio.behind(true)
        rest()
        last = UIApplication.shared.beginBackgroundTask { [weak self] in self?.rest() }
        guard last != .invalid else { return }
        // Finish pending transfers before iOS has to revoke the background assertion.
        let task = DispatchWorkItem { [weak self] in self?.rest() }
        finish = task
        DispatchQueue.main.asyncAfter(deadline: .now() + 15, execute: task)
    }

    func sceneWillEnterForeground(_: UIScene) {
        Host.shared.radio.behind(false)
        Engine.tell("awake")
        rest()
    }

    private func rest() {
        finish?.cancel()
        finish = nil
        guard last != .invalid else { return }
        UIApplication.shared.endBackgroundTask(last)
        last = .invalid
    }
}

import AppKit
import SwiftUI

@main struct SKGoApplication: App {
    @NSApplicationDelegateAdaptor(ApplicationDelegate.self) private var appDelegate
    @StateObject private var host: NativeHost
    @StateObject private var application: ApplicationState
    @Environment(\.scenePhase) private var scenePhase
    private let appTitle = Bundle.main.infoDictionary?["TokenCacheWindowTitle"] as? String ?? "Token Cache"

    init() {
        let host = NativeHost()
        _host = StateObject(wrappedValue: host)
        _application = StateObject(wrappedValue: ApplicationState(host: host))
    }

    var body: some Scene {
        Window(appTitle, id: "library") {
            if host.url != nil {
                ApplicationView(state: application)
                    .frame(minWidth: 780, minHeight: 500)
            } else {
                ContentUnavailableView("Couldn’t start Token Cache", systemImage: "exclamationmark.triangle",
                                       description: Text(host.failure ?? "Starting the local store…"))
            }
        }
        .defaultSize(width: 1100, height: 720)
        .onChange(of: scenePhase) { _, phase in
            if phase == .background { host.didEnterBackground() }
            else if phase == .active { host.didBecomeActive() }
        }
        MenuBarExtra {
            CacheMenu(application: application, title: appTitle)
        } label: {
            Label(appTitle, systemImage: "tray.full")
        }
    }
}

private struct CacheMenu: View {
    @ObservedObject var application: ApplicationState
    let title: String
    @Environment(\.openWindow) private var openWindow

    var body: some View {
        Button("Open " + title) {
            openWindow(id: "library")
            NSApp.activate(ignoringOtherApps: true)
        }
        Button("Reload Library") { Task { await application.reload() } }
            .disabled(application.busy)
        Divider()
        Button("Quit " + title) { NSApp.terminate(nil) }
    }
}

final class ApplicationDelegate: NSObject, NSApplicationDelegate {
    func applicationDidFinishLaunching(_ notification: Notification) {
        NSApp.setActivationPolicy(.regular)
        if Bundle.main.infoDictionary?["TokenCacheWindowTitle"] == nil {
            DispatchQueue.main.async { NSApp.activate(ignoringOtherApps: true) }
        }
    }

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows: Bool) -> Bool {
        true
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool {
        false
    }

    func applicationWillTerminate(_ notification: Notification) { NativeHost.active?.shutdown() }
}

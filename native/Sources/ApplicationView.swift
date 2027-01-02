import AppKit
import SKGoNative
import SwiftUI
import UniformTypeIdentifiers

struct Topic: Decodable, Identifiable {
    let id, name, parentID, cadence, rateLimit, refreshed, indexed, indexState, path: String
    let revision, sourceCount: Int
}

struct Source: Decodable, Identifiable {
    let id, title, kind, reference, timestamp, note, file, image: String

    var icon: String {
        switch kind {
        case "web": "globe"
        case "video": "film"
        default: "doc.text"
        }
    }

    var location: String {
        if kind == "local" { return reference }
        return URL(string: reference)?.host ?? (reference.isEmpty ? "Local text" : reference)
    }
}

struct Snapshot: Decodable {
    var topics: [Topic]?
    var sources: [Source]?
    var index = ""
    var selectedID = ""
    var message = ""
    var problem = ""
}

@MainActor final class ApplicationState: ObservableObject {
    @Published var snapshot = Snapshot()
    @Published var busy = false
    @Published var problem = ""
    private let api: NativeAPI?

    var topics: [Topic] { snapshot.topics ?? [] }
    var sources: [Source] { snapshot.sources ?? [] }
    var topic: Topic? { topics.first { $0.id == snapshot.selectedID } }

    init(host: NativeHost) {
        if let origin = host.url?.absoluteString {
            let client = RemoteClient(origin: origin)
            api = NativeAPI(core: client)
            host.onShutdown = { Task { await client.shutdown() } }
        } else {
            api = nil
        }
        Task { _ = await open("") }
    }

    func open(_ id: String) async -> Bool {
        guard let api else { return false }
        return await receive { try await api.inspectCache(id) }
    }

    func reload() async { _ = await open(snapshot.selectedID) }

    func change(_ fields: [String: String]) async -> Bool {
        guard let api else { return false }
        return await receive {
            let data = try JSONEncoder().encode(fields)
            return try await api.changeCache(String(decoding: data, as: UTF8.self))
        }
    }

    private func receive(_ operation: () async throws -> String) async -> Bool {
        guard !busy else { return false }
        busy = true
        problem = ""
        defer { busy = false }
        do {
            let payload = try await operation()
            let result = try JSONDecoder().decode(Snapshot.self, from: Data(payload.utf8))
            guard result.problem.isEmpty else {
                problem = result.problem
                return false
            }
            snapshot = result
            return true
        } catch {
            problem = String(describing: error)
            return false
        }
    }
}

private struct TopicNode: Identifiable {
    let topic: Topic
    let children: [TopicNode]?
    var id: String { topic.id }

    static func tree(_ topics: [Topic], parent: String = "", seen: Set<String> = []) -> [TopicNode] {
        topics.filter { $0.parentID == parent && !seen.contains($0.id) }.map { topic in
            let nodes = tree(topics, parent: topic.id, seen: seen.union([topic.id]))
            return TopicNode(topic: topic, children: nodes.isEmpty ? nil : nodes)
        }
    }
}

private enum CacheTab: String, CaseIterable {
    case sources = "Sources", library = "Library", index = "Index"
}

private enum EditorMode: String, Identifiable {
    case create, child, clone, source, metadata
    var id: Self { self }

    var title: String {
        switch self {
        case .create: "New Cache"
        case .child: "New Subtopic"
        case .clone: "Clone Cache"
        case .source: "Add Source"
        case .metadata: "Refresh Metadata"
        }
    }

    var confirm: String {
        switch self {
        case .create, .child: "Create"
        case .clone: "Clone"
        case .source: "Add Source"
        case .metadata: "Save"
        }
    }
}

struct ApplicationView: View {
    @ObservedObject var state: ApplicationState
    @State private var tab: CacheTab = .sources
    @State private var editor: EditorMode?
    @State private var selectedSource: String?
    @State private var search = ""

    private var sources: [Source] {
        guard !search.isEmpty else { return state.sources }
        return state.sources.filter {
            [$0.title, $0.reference, $0.note, $0.timestamp].contains {
                $0.localizedCaseInsensitiveContains(search)
            }
        }
    }

    var body: some View {
        NavigationSplitView {
            sidebar
                .navigationSplitViewColumnWidth(min: 195, ideal: 235, max: 300)
        } detail: {
            if let topic = state.topic {
                detail(topic)
            } else {
                ContentUnavailableView {
                    Label("Your topic library", systemImage: "tray.full")
                } description: {
                    Text(state.topics.isEmpty ? "Create a cache or import a portable cache folder." : "Select a cache to see its sources and index.")
                } actions: {
                    Button("New Cache") { editor = .create }.buttonStyle(.borderedProminent)
                    Button("Import Cache…", action: importCache)
                }
            }
        }
        .sheet(item: $editor) { mode in
            CacheEditor(state: state, mode: mode, topic: state.topic)
        }
        .alert("Token Cache", isPresented: Binding(
            get: { editor == nil && !state.problem.isEmpty },
            set: { if !$0 { state.problem = "" } }
        )) {
            Button("OK", role: .cancel) { state.problem = "" }
        } message: {
            Text(state.problem)
        }
        .onChange(of: state.snapshot.selectedID) {
            tab = .sources
            search = ""
            selectedSource = nil
        }
    }

    private var sidebar: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack {
                Text("Topics").font(.headline)
                Spacer()
                Button { editor = .create } label: { Image(systemName: "plus") }
                    .buttonStyle(.borderless)
                    .help("New Cache")
                    .accessibilityLabel("New Cache")
            }
            .padding(16)
            List(selection: Binding(
                get: { state.snapshot.selectedID.isEmpty ? nil : state.snapshot.selectedID },
                set: { id in if let id { Task { _ = await state.open(id) } } }
            )) {
                OutlineGroup(TopicNode.tree(state.topics), children: \.children) { node in
                    HStack {
                        Label(node.topic.name, systemImage: node.children == nil ? "folder" : "folder.fill")
                            .lineLimit(1)
                        Spacer()
                        Text("\(node.topic.sourceCount)").font(.caption.monospacedDigit()).foregroundStyle(.secondary)
                    }
                    .tag(node.id)
                }
            }
            .listStyle(.sidebar)
            Divider()
            HStack {
                Button(action: importCache) { Label("Import Cache…", systemImage: "square.and.arrow.down") }
                    .buttonStyle(.plain)
                Spacer()
                Button { Task { await state.reload() } } label: { Image(systemName: "arrow.clockwise") }
                    .buttonStyle(.borderless)
                    .accessibilityLabel("Reload Library")
                    .help("Reload Library")
                    .disabled(state.busy)
            }
            .padding(16)
        }
    }

    private func detail(_ topic: Topic) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            header(topic)
            HStack {
                Picker("View", selection: $tab) {
                    ForEach(CacheTab.allCases, id: \.self) { Text($0.rawValue).tag($0) }
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .frame(width: 265)
                Spacer()
                if tab != .index {
                    TextField("Filter sources", text: $search)
                        .textFieldStyle(.roundedBorder)
                        .frame(width: 180)
                }
            }
            .padding(.horizontal, 24)
            .padding(.vertical, 12)
            Divider()
            switch tab {
            case .sources: sourcesView
            case .library: libraryView
            case .index: indexView(topic)
            }
            Divider()
            HStack {
                Image(systemName: "internaldrive")
                Text(state.busy ? "Working…" : (state.snapshot.message.isEmpty ? "Local cache" : state.snapshot.message))
                Spacer()
                if state.busy { ProgressView().controlSize(.small) }
            }
            .font(.caption)
            .foregroundStyle(.secondary)
            .padding(.horizontal, 24)
            .padding(.vertical, 9)
        }
    }

    private func header(_ topic: Topic) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .top) {
                VStack(alignment: .leading, spacing: 5) {
                    if let parent = state.topics.first(where: { $0.id == topic.parentID }) {
                        Text(parent.name).font(.caption).foregroundStyle(.secondary)
                    }
                    Text(topic.name).font(.largeTitle.bold()).textSelection(.enabled)
                }
                Spacer()
                Button { editor = .source } label: { Label("Add Source", systemImage: "plus") }
                    .buttonStyle(.borderedProminent)
                Menu {
                    Button("New Subtopic…") { editor = .child }
                    Button("Clone Cache…") { editor = .clone }
                    Button("Refresh Metadata…") { editor = .metadata }
                    Divider()
                    Button("Reveal Cache in Finder") { reveal(topic.path) }
                } label: {
                    Label("Cache Actions", systemImage: "ellipsis.circle").labelStyle(.iconOnly)
                }
                .accessibilityLabel("Cache Actions")
            }
            HStack(spacing: 12) {
                Label("\(topic.sourceCount) \(topic.sourceCount == 1 ? "source" : "sources")", systemImage: "doc.on.doc")
                Label("Revision \(topic.revision)", systemImage: "clock.arrow.circlepath")
                Label(topic.indexed.isEmpty ? "Index not built" : (topic.indexState == "stale" ? "Index needs rebuild" : "Index built"),
                      systemImage: "list.bullet.rectangle")
                Spacer()
                Button("Build Index") {
                    Task {
                        if await state.change(["action": "index", "id": topic.id]) { tab = .index }
                    }
                }
            }
            .font(.callout)
            .foregroundStyle(.secondary)
            HStack(spacing: 8) {
                Text("Refresh: \(topic.cadence.isEmpty ? "Manual" : topic.cadence) · Rate limit: \(topic.rateLimit.isEmpty ? "Unset" : topic.rateLimit)")
                Text("· Metadata only")
            }
            .font(.caption)
            .foregroundStyle(.secondary)
        }
        .padding(.horizontal, 24)
        .padding(.top, 20)
        .padding(.bottom, 8)
        .disabled(state.busy)
    }

    private var sourcesView: some View {
        Group {
            if sources.isEmpty {
                ContentUnavailableView(
                    search.isEmpty ? "Add your first source" : "No matching sources",
                    systemImage: search.isEmpty ? "doc.badge.plus" : "magnifyingglass",
                    description: Text(search.isEmpty ? "Save local text, a web reference, or a video timestamp." : "Try a different filter.")
                )
            } else {
                HSplitView {
                    List(sources, selection: $selectedSource) { source in
                        HStack(alignment: .top, spacing: 10) {
                            Image(systemName: source.icon).foregroundStyle(Color.accentColor).frame(width: 18)
                            VStack(alignment: .leading, spacing: 4) {
                                Text(source.title).font(.callout.weight(.medium))
                                Text([source.kind.capitalized, source.timestamp, source.location].filter { !$0.isEmpty }.joined(separator: " · "))
                                    .font(.caption).foregroundStyle(.secondary).lineLimit(1)
                            }
                            Spacer(minLength: 0)
                        }
                        .padding(.vertical, 6)
                        .tag(source.id)
                    }
                    .listStyle(.inset)
                    .frame(minWidth: 195, idealWidth: 260)
                    if let source = sources.first(where: { $0.id == selectedSource }) ?? sources.first {
                        SourceInspector(source: source)
                            .frame(minWidth: 260, maxWidth: .infinity, maxHeight: .infinity)
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private var libraryView: some View {
        let files = sources.filter { !$0.file.isEmpty || !$0.image.isEmpty }
        return Group {
            if files.isEmpty {
                ContentUnavailableView("No local files", systemImage: "folder", description: Text("Stored originals, text and screenshots appear here."))
            } else {
                List(files) { source in
                    HStack {
                        Label(source.title, systemImage: source.icon)
                        Spacer()
                        if !source.file.isEmpty {
                            if source.kind == "local" {
                                Button("Reveal Original") { reveal(source.file) }
                            } else {
                                Button("Open Text") { openLocal(source.file) }
                            }
                        }
                        if !source.image.isEmpty { Button("Open Screenshot") { openLocal(source.image) } }
                    }
                    .padding(.vertical, 5)
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private func indexView(_ topic: Topic) -> some View {
        Group {
            if state.snapshot.index.isEmpty {
                ContentUnavailableView("No routing index yet", systemImage: "list.bullet.rectangle",
                                       description: Text("Build Index creates a local Markdown catalog with source citations."))
            } else {
                ScrollView {
                    VStack(alignment: .leading, spacing: 12) {
                        HStack {
                            Text("Local routing index").font(.headline)
                            Spacer()
                            Button("Reveal Index") { reveal(topic.path + "/index/README.md") }
                        }
                        if !topic.refreshed.isEmpty { Text("Sources updated \(topic.refreshed)").font(.caption).foregroundStyle(.secondary) }
                        if !topic.indexed.isEmpty { Text("Built \(topic.indexed)").font(.caption).foregroundStyle(.secondary) }
                        if !state.sources.isEmpty {
                            Menu("Inspect Citation") {
                                ForEach(state.sources) { source in
                                    Button(source.title) { selectedSource = source.id; search = ""; tab = .sources }
                                }
                            }
                        }
                        Text(state.snapshot.index)
                            .font(.system(.callout, design: .monospaced))
                            .textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .padding(24)
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private func importCache() {
        guard let path = choosePath(directory: true, prompt: "Import") else { return }
        Task { _ = await state.change(["action": "import", "path": path]) }
    }
}

private struct SourceInspector: View {
    let source: Source

    private var referenceURL: URL? {
        guard source.kind != "local", let url = URL(string: source.reference),
              ["http", "https"].contains(url.scheme ?? "") else { return nil }
        return url
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                Label(source.kind.capitalized, systemImage: source.icon).font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                Text(source.title).font(.title2.bold()).textSelection(.enabled)
                if !source.timestamp.isEmpty {
                    Label(source.timestamp, systemImage: "play.circle").font(.callout.monospacedDigit())
                }
                if let url = referenceURL {
                    Link(source.reference, destination: url).font(.callout).lineLimit(2)
                } else if source.kind == "local" {
                    Text(source.reference).font(.callout).textSelection(.enabled)
                }
                if !source.note.isEmpty {
                    Text(source.note).textSelection(.enabled)
                }
                if !source.image.isEmpty {
                    if let image = NSImage(contentsOfFile: source.image) {
                        Image(nsImage: image).resizable().scaledToFit().clipShape(.rect(cornerRadius: 8))
                            .accessibilityLabel("Saved video screenshot")
                    }
                    Button("Open Screenshot") { openLocal(source.image) }
                } else if source.kind == "video" {
                    Text("No screenshot attached").font(.callout).foregroundStyle(.secondary)
                }
                if source.kind == "local" && !source.file.isEmpty {
                    Button("Reveal Original") { reveal(source.file) }
                } else if !source.file.isEmpty {
                    Button("Open Stored Text") { openLocal(source.file) }
                    if let preview = preview(), preview != source.note {
                        Text(preview).font(.system(.callout, design: .monospaced)).textSelection(.enabled)
                    }
                } else if source.kind == "web" {
                    Text("Reference only").font(.callout).foregroundStyle(.secondary)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(20)
        }
    }
    private func preview() -> String? {
        guard let handle = FileHandle(forReadingAtPath: source.file) else { return nil }
        defer { try? handle.close() }
        guard let bytes = try? handle.read(upToCount: 4096), !bytes.isEmpty else { return nil }
        return String(decoding: bytes, as: UTF8.self)
    }

}

private struct CacheEditor: View {
    @ObservedObject var state: ApplicationState
    let mode: EditorMode
    let topic: Topic?
    @Environment(\.dismiss) private var dismiss
    @State private var name = ""
    @State private var kind = "text"
    @State private var reference = ""
    @State private var timestamp = ""
    @State private var note = ""
    @State private var path = ""
    @State private var imagePath = ""
    @State private var cadence = ""
    @State private var rateLimit = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            Text(mode.title).font(.title2.bold())
            switch mode {
            case .create, .child, .clone:
                if mode == .child, let topic { Text("In \(topic.name)").foregroundStyle(.secondary) }
                TextField("Cache name", text: $name).textFieldStyle(.roundedBorder)
            case .metadata:
                Text("These fields record intent. Refresh and collection are manual.").foregroundStyle(.secondary)
                TextField("Cadence, e.g. Weekly", text: $cadence)
                TextField("Rate limit, e.g. 1 request per minute", text: $rateLimit)
            case .source:
                Picker("Source type", selection: $kind) {
                    Text("Text").tag("text")
                    Text("Web").tag("web")
                    Text("Video").tag("video")
                }
                .pickerStyle(.segmented)
                TextField("Source title", text: $name).textFieldStyle(.roundedBorder)
                if kind != "text" {
                    TextField("Reference URL", text: $reference).textFieldStyle(.roundedBorder)
                }
                if kind == "video" {
                    TextField("Timestamp, e.g. 01:40", text: $timestamp).textFieldStyle(.roundedBorder)
                    Button(imagePath.isEmpty ? "Attach Screenshot…" : URL(fileURLWithPath: imagePath).lastPathComponent) {
                        if let value = choosePath(types: [.image], prompt: "Attach") { imagePath = value }
                    }
                }
                if kind == "text" {
                    Button(path.isEmpty ? "Choose Local Text…" : URL(fileURLWithPath: path).lastPathComponent) {
                        if let value = choosePath(prompt: "Choose") { path = value }
                    }
                }
                VStack(alignment: .leading, spacing: 5) {
                    Text(kind == "text" ? "Text or notes" : "Notes").font(.callout).foregroundStyle(.secondary)
                    TextEditor(text: $note)
                        .frame(height: 85)
                        .border(.quaternary)
                        .accessibilityLabel(kind == "text" ? "Text or notes" : "Notes")
                }
            }
            if !state.problem.isEmpty { Text(state.problem).foregroundStyle(.red) }
            HStack {
                Spacer()
                Button("Cancel", role: .cancel) { state.problem = ""; dismiss() }
                    .keyboardShortcut(.cancelAction)
                Button(mode.confirm) {
                    Task { if await state.change(request) { dismiss() } }
                }
                .keyboardShortcut(.defaultAction)
                .disabled(state.busy || (mode != .metadata && name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty))
            }
        }
        .padding(24)
        .frame(width: 450)
        .onAppear {
            if mode == .clone { name = (topic?.name ?? "") + " Copy" }
            cadence = topic?.cadence ?? ""
            rateLimit = topic?.rateLimit ?? ""
        }
    }

    private var request: [String: String] {
        let id = topic?.id ?? ""
        switch mode {
        case .create: return ["action": "create", "name": name]
        case .child: return ["action": "create", "name": name, "parentID": id]
        case .clone: return ["action": "clone", "name": name, "id": id]
        case .metadata: return ["action": "metadata", "id": id, "cadence": cadence, "rateLimit": rateLimit]
        case .source:
            return ["action": "add", "id": id, "kind": kind, "title": name, "reference": reference,
                    "timestamp": timestamp, "note": note, "path": kind == "video" ? "" : path,
                    "imagePath": kind == "video" ? imagePath : ""]
        }
    }
}

@MainActor private func choosePath(directory: Bool = false, types: [UTType] = [], prompt: String) -> String? {
    let panel = NSOpenPanel()
    panel.canChooseDirectories = directory
    panel.canChooseFiles = !directory
    panel.allowsMultipleSelection = false
    panel.allowedContentTypes = types
    panel.prompt = prompt
    return panel.runModal() == .OK ? panel.url?.path : nil
}

@MainActor private func reveal(_ path: String) {
    NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: path)])
}

@MainActor private func openLocal(_ path: String) {
    NSWorkspace.shared.open(URL(fileURLWithPath: path))
}

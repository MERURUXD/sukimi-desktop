import AppKit

let args = CommandLine.arguments
func option(_ name: String) -> String? {
    guard let i = args.firstIndex(of: name), i + 1 < args.count else { return nil }
    return args[i + 1]
}

setbuf(stdout, nil)
let app = NSApplication.shared
app.setActivationPolicy(.regular)
let lab = Lab(auto: args.contains("--auto"), only: option("--only"), logPath: option("--log"))
app.delegate = lab
app.run()

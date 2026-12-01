import SwiftUI

struct LidPromptModalView: View {
    @ObservedObject var model: AwakePopoverModel
    let isSheet: Bool
    let onConfirm: (_ withLidSupport: Bool, _ dontAskAgain: Bool) -> Void
    let onCancel: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack(spacing: 10) {
                ZStack {
                    Circle()
                        .fill(Color.accentColor.opacity(0.14))
                        .frame(width: 34, height: 34)
                    Image(systemName: "laptopcomputer")
                        .font(.system(size: 16, weight: .semibold))
                        .foregroundColor(.accentColor)
                }

                VStack(alignment: .leading, spacing: 2) {
                    Text("Keep Running With Lid Closed?")
                        .font(.system(size: 13, weight: .semibold))
                        .foregroundColor(.primary)
                    Text("For this session only")
                        .font(.system(size: 11))
                        .foregroundColor(.secondary)
                }

                Spacer()
            }

            Text("By default, Awake only keeps your Mac awake while the screen is open. You can also allow tasks to continue when you fold your MacBook lid.")
                .font(.system(size: 12))
                .foregroundColor(.secondary)
                .fixedSize(horizontal: false, vertical: true)

            if !model.sudoersConfigured {
                HStack(alignment: .top, spacing: 6) {
                    Image(systemName: "lock.shield")
                        .font(.system(size: 11))
                        .foregroundColor(.secondary)
                        .padding(.top, 1)
                    Text("First-time setup: macOS will ask for your password once to allow closed-lid mode.")
                        .font(.system(size: 11))
                        .foregroundColor(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .padding(8)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Color.primary.opacity(0.04), in: RoundedRectangle(cornerRadius: 7))
            }

            Toggle("Don't ask again (can be re-enabled in Settings)", isOn: $model.lidPromptDontAskAgain)
                .toggleStyle(.checkbox)
                .font(.system(size: 11))
                .foregroundColor(.secondary)

            VStack(spacing: 7) {
                Button {
                    onConfirm(true, model.lidPromptDontAskAgain)
                } label: {
                    Text(model.sudoersConfigured ? "Keep Running With Lid Closed" : "Keep Running With Lid Closed…")
                        .font(.system(size: 12, weight: .semibold))
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 6)
                }
                .buttonStyle(.borderedProminent)
                .controlSize(.regular)

                HStack(spacing: 8) {
                    Button {
                        onConfirm(false, model.lidPromptDontAskAgain)
                    } label: {
                        Text("Screen Open Only")
                            .font(.system(size: 12, weight: .medium))
                            .frame(maxWidth: .infinity)
                            .padding(.vertical, 4)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.regular)

                    Button("Cancel", action: onCancel)
                        .buttonStyle(.plain)
                        .font(.system(size: 12))
                        .foregroundColor(.secondary)
                        .padding(.horizontal, 8)
                }
            }
        }
        .padding(16)
        .frame(width: isSheet ? 380 : nil, alignment: .leading)
        .background(
            isSheet
                ? AnyShapeStyle(Color(NSColor.windowBackgroundColor))
                : AnyShapeStyle(Color(NSColor.controlBackgroundColor))
        )
        .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 10, style: .continuous)
                .stroke(Color.primary.opacity(isSheet ? 0 : 0.12), lineWidth: 1)
        )
        .shadow(color: isSheet ? .clear : Color.black.opacity(0.22), radius: 14, y: 4)
    }
}

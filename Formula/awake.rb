# Homebrew Formula for Awake CLI (source build, zero notarization required)
# To publish as a personal tap:
#   1. Create repo https://github.com/ChuBu0012/homebrew-awake
#   2. Copy this file to Formula/awake.rb in that repo
#   3. After pushing tag v1.2.0, compute SHA-256 of the GitHub source tarball:
#        curl -sL https://github.com/ChuBu0012/awake/archive/refs/tags/v1.2.0.tar.gz | shasum -a 256
#   4. Replace REPLACE_WITH_RELEASE_TARBALL_SHA256 below
#   5. Users install with:
#        brew tap ChuBu0012/awake
#        brew install awake

class Awake < Formula
  desc "Local macOS sleep prevention CLI for AI agents, builds, and long tasks"
  homepage "https://github.com/ChuBu0012/awake"
  url "https://github.com/ChuBu0012/awake/archive/refs/tags/v1.2.0.tar.gz"
  sha256 "REPLACE_WITH_RELEASE_TARBALL_SHA256"
  license "MIT"

  depends_on "go" => :build
  depends_on :macos

  def install
    ENV["MACOSX_DEPLOYMENT_TARGET"] = "12.0"
    system "go", "build", *std_go_args(ldflags: "-s -w"), "./cmd/awake"
    libexec.install "scripts/setup-sudoers.sh"
    chmod 0700, libexec/"setup-sudoers.sh"
  end

  def caveats
    <<~EOS
      Standard sleep prevention uses /usr/bin/caffeinate with zero sudo permissions.
      For optional lid-closed (clamshell) support, run once:
        #{libexec}/setup-sudoers.sh
    EOS
  end

  test do
    assert_match "Awake", shell_output("#{bin}/awake help")
  end
end

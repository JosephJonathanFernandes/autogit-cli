class Autogit < Formula
  desc "Safe automatic Git add, commit & push runner with optional local RepoMemory"
  homepage "https://github.com/JosephJonathanFernandes/autogit-cli"
  version "1.5.0"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/JosephJonathanFernandes/autogit-cli/releases/download/v1.5.0/autogit-v1.5.0-darwin-arm64.tar.gz"
    else
      url "https://github.com/JosephJonathanFernandes/autogit-cli/releases/download/v1.5.0/autogit-v1.5.0-darwin-amd64.tar.gz"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "https://github.com/JosephJonathanFernandes/autogit-cli/releases/download/v1.5.0/autogit-v1.5.0-linux-arm64.tar.gz"
    else
      url "https://github.com/JosephJonathanFernandes/autogit-cli/releases/download/v1.5.0/autogit-v1.5.0-linux-amd64.tar.gz"
    end
  end

  def install
    bin.install "autogit"
  end

  test do
    assert_match "autogit v#{version}", shell_output("#{bin}/autogit version")
  end
end

package modot

// Codebase-only prelude layer.
lazy_tools: {
	golangci_lint: {
		ref:  *"github:golangci/golangci-lint" | string
		bins: *["golangci-lint"] | [...string]
	}
	shellcheck: {
		ref:  *"registry:shellcheck" | string
		bins: *["shellcheck"] | [...string]
	}
	ruff: {
		ref:  *"github:astral-sh/ruff" | string
		bins: *["ruff"] | [...string]
	}
	actionlint: {
		ref:  *"github:rhysd/actionlint" | string
		bins: *["actionlint"] | [...string]
	}
	biome: {
		ref:  *"registry:biome" | string
		bins: *["biome"] | [...string]
	}
	nodejs: {
		ref:  *"registry:nodejs" | string
		bins: *["node", "npm", "npx"] | [...string]
	}
	ci_status: {
		ref:  *"github:lucasew/ci-status" | string
		bins: *["ci-status"] | [...string]
	}
	govulncheck: {
		ref:  *"mise:go:golang.org/x/vuln/cmd/govulncheck" | string
		bins: *["govulncheck"] | [...string]
	}
	patlint: {
		ref:  *"registry:patlint" | string
		bins: *["patlint"] | [...string]
	}
	deslop_please_rs: {
		ref:  *"github:deterministic-machines/deslop-please" | string
		bins: *["deslop-please"] | [...string]
	}
	taskfile: {
		ref:  *"github:go-task/task" | string
		bins: *["task"] | [...string]
	}
}

lint: {
	tools: {
		"golangci-lint": {
			detect: {
				"00-go-mod": {path: "go.mod", enable: true}
			}
			needs: {golangci_lint: true}
			cmd: [
				"golangci-lint", "run",
				"--output.sarif.path=stdout",
				"--show-stats=false",
				"--issues-exit-code=0",
			]
			output: "sarif"
		}
		govulncheck: {
			detect: {
				"00-go-mod": {path: "go.mod", enable: true}
			}
			needs: {govulncheck: true}
			cmd: [
				"govulncheck",
				"--format", "sarif", "./...",
			]
			output: "sarif"
		}
		ruff: {
			detect: {
				"00-uv-lock": {path: "uv.lock", enable: true}
			}
			needs: {ruff: true}
			cmd: ["ruff", "check", "--output-format=sarif", "--exit-zero", "."]
			output: "sarif"
		}
		biome: {
			detect: {
				"00-package-json": {path: "package.json", enable: true}
			}
			needs: {biome: true}
			cmd: ["biome", "lint", "--reporter=sarif", "."]
			output: "sarif"
		}
		actionlint: {
			detect: {
				"00-workflows": {path: ".github/workflows", enable: true}
			}
			needs: {actionlint: true}
			cmd: ["actionlint", "-format", "{{json .}}"]
			output: "actionlint_json"
		}
		shellcheck: {
			detect: {
				"00-shell": {glob: "**/*.sh", enable: true}
			}
			needs: {shellcheck: true}
			cmd: ["shellcheck", "-f", "json"]
			output: "shellcheck_json"
			args_from_globs: true
		}
		eslint: {
			detect: {
				"00-eslint-bin": {path: "node_modules/.bin/eslint", enable: true}
			}
			cmd: ["node_modules/.bin/eslint", "-f", "json", "."]
			output: "eslint_json"
		}
		// Pack root is the git repository. patlint loads *.rft and .patlint/*.rft
		// there (not recursive). --format sarif is one document on stdout; exit 1
		// still carries that document when findings remain.
		patlint: {
			detect: {
				"00-patlint-dir": {path: ".patlint", enable: true}
				"10-rft": {glob: "*.rft", enable: true}
			}
			needs: {patlint: true}
			cmd: ["patlint", "run", "--format", "sarif", "--", "."]
			output: "sarif"
		}
		// Rust workspaces only (the -rs suffix leaves room for siblings).
		// deslop-please reads the workspace through rust-analyzer; --sarif is a
		// SARIF 2.1.0 document on stdout, and exit 1 still carries it while
		// findings remain.
		"deslop-please-rs": {
			detect: {
				"00-cargo-toml": {path: "Cargo.toml", enable: true}
			}
			needs: {deslop_please_rs: true}
			cmd: ["deslop-please", "--sarif"]
			output: "sarif"
		}
	}
}

formatter: {
	tools: {
		gofmt: {
			detect: {
				"00-go-mod": {path: "go.mod", enable: true}
			}
			cmd: ["gofmt", "-w", "."]
		}
		ruff: {
			detect: {
				"00-uv-lock": {path: "uv.lock", enable: true}
			}
			needs: {ruff: true}
			cmd: ["ruff", "format", "."]
		}
		biome: {
			detect: {
				"00-package-json": {path: "package.json", enable: true}
			}
			needs: {biome: true}
			cmd: ["biome", "format", "--write", "."]
		}
		prettier: {
			detect: {
				"00-prettier-bin": {path: "node_modules/.bin/prettier", enable: true}
			}
			cmd: ["node_modules/.bin/prettier", "--write", "."]
		}
	}
}

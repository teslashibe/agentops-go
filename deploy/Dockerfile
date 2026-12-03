# agentops-runner: containerized fix executor.
#
# Build:  docker build -f deploy/Dockerfile -t agentops-runner .
# Run:    docker run --rm \
#           -e AGENTOPS_REPO=teslashibe/smore \
#           -e AGENTOPS_ISSUE_NUMBER=57 \
#           -e GH_TOKEN=$GH_TOKEN \
#           -e ANTHROPIC_API_KEY=$ANTHROPIC_API_KEY \
#           agentops-runner < prompt.txt
#
# The container ships git, gh, the Claude Code CLI (the default codegen-go
# executor), and the agentops-runner binary. It pulls a fresh checkout of the
# target repo, runs the agent, and opens a fix PR.

# ---- build stage ----
FROM golang:1.26.11 AS build
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/agentops-runner ./cmd/agentops-runner

# ---- runtime stage ----
FROM node:22-bookworm-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends git ca-certificates curl gnupg \
 && curl -fsSL https://cli.github.com/packages/githubcli-archive-keyring.gpg \
      | dd of=/usr/share/keyrings/githubcli-archive-keyring.gpg \
 && echo "deb [arch=$(dpkg --print-architecture) signed-by=/usr/share/keyrings/githubcli-archive-keyring.gpg] https://cli.github.com/packages stable main" \
      > /etc/apt/sources.list.d/github-cli.list \
 && apt-get update && apt-get install -y --no-install-recommends gh \
 && rm -rf /var/lib/apt/lists/*

# Claude Code CLI is the default codegen-go executor. Override CODEGEN_AGENT /
# CODEGEN_COMMAND to use a different agent.
RUN npm install -g @anthropic-ai/claude-code

COPY --from=build /out/agentops-runner /usr/local/bin/agentops-runner

ENV CODEGEN_AGENT=claude-code
ENTRYPOINT ["agentops-runner"]

@echo off
rem Wrapper for scripts/agent.mjs in cmd and PowerShell on Windows: scripts\agent.cmd <command>
rem (Git Bash, macOS and Linux use scripts/agent.) See scripts/agent.mjs for the commands.
node "%~dp0agent.mjs" %*

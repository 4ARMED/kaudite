/*
Copyright © 2024 4ARMED Limited <code@4armed.com>
*/
package cmd

import (
	"log/slog"
	"os"

	"github.com/4armed/kaudite/pkg/escalate"
	"github.com/spf13/cobra"
)

var (
	// Executable is the name shown by Cobra when we use its cli command
	Executable = "kaudite"

	// GitVersion is overridden by Makefile with git information
	GitVersion = "NoGitVersion"

	rootCmd = &cobra.Command{
		Use:          Executable,
		Version:      GitVersion,
		Short:        "Kubernetes Audit Tool",
		Long:         `Kubernetes Audit Tool from 4ARMED`,
		SilenceUsage: true,
	}

	verbose bool
)

func Execute() {
	rootCmd.AddCommand(Dump())
	rootCmd.AddCommand(Escalate(&escalate.Config{}))

	err := rootCmd.Execute()
	if err != nil {
		os.Exit(1)
	}
}

func init() {
	rootCmd.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "Enable verbose mode")

	rootCmd.PersistentPreRun = func(cmd *cobra.Command, args []string) {
		logOpts := &slog.HandlerOptions{
			Level: slog.LevelInfo,
		}

		if verbose {
			logOpts.Level = slog.LevelDebug
		}

		logger := slog.New(slog.NewTextHandler(os.Stdout, logOpts))
		slog.SetDefault(logger)
	}
}

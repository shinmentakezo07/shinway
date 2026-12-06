package pluginhost

import "testing"

func TestValidPluginRequiresExecutorFormats(t *testing.T) {
	plugin := validTestPlugin("executor-plugin")
	plugin.Capabilities.UsagePlugin = nil
	plugin.Capabilities.Executor = &fakeExecutor{identifier: "provider"}

	if validPlugin(plugin) {
		t.Fatal("validPlugin accepted an executor without input/output formats")
	}

	plugin.Capabilities.ExecutorInputFormats = []string{"openai"}
	plugin.Capabilities.ExecutorOutputFormats = []string{"openai"}
	if !validPlugin(plugin) {
		t.Fatal("validPlugin rejected an executor with input/output formats")
	}
}

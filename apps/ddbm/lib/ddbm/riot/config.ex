defmodule Ddbm.Riot.Config do
  def discovery_poll_seconds, do: get(:discovery_poll_seconds, 60)
  def tracking_poll_seconds, do: get(:tracking_poll_seconds, 120)
  def history_poll_seconds, do: get(:history_poll_seconds, 180)
  def result_poll_seconds, do: get(:result_poll_seconds, 120)

  defp get(key, default), do: Application.get_env(:ddbm, Ddbm.Riot, [])[key] || default
end

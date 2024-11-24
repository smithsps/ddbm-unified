import { REST, Routes } from "discord.js";
import tokens from "./tokens.ts";
import recycleCommands from "./utility/recycle-commands.ts";

const ListOfCommands = [
  tokens,
  recycleCommands
];

export default ListOfCommands;

const rest = new REST().setToken(Deno.env.get("DISCORD_TOKEN")!);

export const deployCommands = async () => {
  const commands = ListOfCommands.map((command) =>
    command.data.toJSON()
  );

  try {
    console.log(
      `Started refreshing ${commands.length} application (/) commands.`,
    );

    const data: unknown = await rest.put(
      Routes.applicationCommands(Deno.env.get("DISCORD_APP_ID")!),
      { body: commands },
    );

    console.log(
      `Successfully reloaded ${(data as unknown[]).length} application (/) commands.`,
    );
  } catch (error) {
    console.error(error);
  }
};

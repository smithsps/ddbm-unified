import tokens from "./tokens/tokens.ts";
import recycleCommand from "./utility/recycle-command.ts";
import deleteCommands from "./utility/delete-command.ts";
import tokenAdmin from "./token-admin/token-admin.ts";
import { Client, Collection } from "discord.js";

const ListOfCommands = [
  tokens,
  recycleCommand,
  deleteCommands,
  tokenAdmin,
];

export const setupCommands = (client: Client) => {
  client.commands = new Collection();

  for (const command of ListOfCommands) {
    client.commands.set(command.data.name, command);
  }
}

export default ListOfCommands;


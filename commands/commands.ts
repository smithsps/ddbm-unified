import tokens from "./tokens/tokens.ts";
import recycleCommand from "./utility/recycle-command.ts";
import deleteCommands from "./utility/delete-command.ts";
import tokenAdmin from "./token-admin/token-admin.ts";
import { Client, Collection } from "discord.js";
import register from "./register/register.ts";
import unregister from "./register/unregister.ts";
import giveToken from "./tokens/give-token.ts";

const ListOfCommands = [
  tokens,
  tokenAdmin,
  giveToken,
  recycleCommand,
  deleteCommands,
  register,
  unregister,
];

export const setupCommands = (client: Client) => {
  client.commands = new Collection();

  for (const command of ListOfCommands) {
    client.commands.set(command.data.name, command);
  }
};

export default ListOfCommands;

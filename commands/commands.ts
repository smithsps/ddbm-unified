import { REST, Routes } from "discord.js";
import tokens from "./tokens.ts";
import recycleCommand from "./utility/recycle-command.ts";
import { CONFIG } from "../config.ts";
import deleteCommands from "./utility/delete-command.ts";

const ListOfCommands = [
  tokens,
  recycleCommand,
  deleteCommands
];

export default ListOfCommands;

const rest = new REST().setToken(CONFIG.TOKEN);

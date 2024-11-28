import tokens from "./tokens/tokens.ts";
import recycleCommand from "./utility/recycle-command.ts";
import deleteCommands from "./utility/delete-command.ts";
import tokenAdmin from "./token-admin/token-admin.ts";

const ListOfCommands = [
  tokens,
  recycleCommand,
  deleteCommands,
  tokenAdmin,
];

export default ListOfCommands;

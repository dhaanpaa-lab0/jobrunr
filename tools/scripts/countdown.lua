-- Referenced from tools/lua_external.tool.yaml with lua_file.
local n = tonumber(args.count) or 3
for i = n, 1, -1 do
  print(i .. "...")
  sleep(1)
end
print("Done, " .. args.name)

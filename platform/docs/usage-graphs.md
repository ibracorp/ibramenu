# Usage graphs

IBRAMENU keeps a week of how busy your servers were, and draws it:

- On the Proxmox page, under the nodes, press **Show graphs**. Choose the nodes (processor and
  memory), the storage (how full it is) or one guest (processor and memory). The page remembers
  that you opened the graphs.
- On the Linux servers page, press **Usage** on a server: load, memory and the disk that holds `/`.
  "Load per CPU" is the 1-minute load average divided by the number of processors, so 1.00 means
  that every processor is busy.

Choose **24 hours** or **7 days**. Move the pointer over a graph, touch it, or use the arrow keys
to read one moment. A gap in a line means that nothing was recorded: IBRAMENU was off, the server
didn't answer, or the guest wasn't running.

It asks nothing extra of your servers. Every five minutes it writes down what it reads anyway, and
it deletes what is older than seven days. That is about 36 KB in the database for each node, guest,
storage or Linux server, so around 2 MB for a homelab with 50 of them. Over 7 days each point is
the average of half an hour, so a short peak looks lower there than in the 24 hours.

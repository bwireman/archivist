We are gonna build a way to test how well archivist works at preventing bugs, following design rules, token usage. 

DOs
1. keep track of all archivist invocations, reads & writes
2. use a dedicated archive for the different projects
3. use the archvist CLI wrapped in a bash script that tracks every single command
4. keep every aspect of the evals isolated 

DONTs
1. use the global archivist
2. use the archivist mcp
3. use a shared context

Steps:
1. create a small crud API todo app in python, that supports adding, removing, completing items, with a sqlite db and a rest API 
2. write test cases that evaluates all the different APIs and passes
3. Set up a framework that can run a task in different scenarios, judge time, token usage, the value of the code written, and take in a cursor agent as the value. Writing all in an isolated and stored way for later evaluation.
    a. each run will run in an isolated environment handed only the ability to write code and use an isolated archivist cli
    b. each rrun will write to a dedicated /tmp/ dir
    c. each run will be handed the same task
    d. each will keep track of it's own time and transcripts

4. different run types are a. No archivist, b. archivist but no preseed, c. archivist + preseed
5. the task will be to add due dates to existing tasks, with support for updating, and filtering the APIs by that due date
6. after each is run an independent bot will evaluate the correctness of the code and report back

